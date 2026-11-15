// Package joboutput captures a command job's output. The bytes are appended to
// jobs/<job_id>.log (JSONL through internal/filestore, one line per retained
// chunk with its observed-byte range and source); the capture's coverage is
// recorded in the job file through the job repository. The quotas are declared
// bounds: reaching one drops further output, logs it and records it in the
// job file; it never blocks the process or its cancellation.
package joboutput

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Error struct {
	Code    seam.Code
	Message string
}

func (e *Error) JobErrorCode() seam.Code { return e.Code }

func (e *Error) Error() string {
	if e == nil {
		return string(seam.CodeJobInvalid)
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

func outputErr(code seam.Code, message string) error { return &Error{Code: code, Message: message} }

// logLine is one retained chunk in jobs/<job_id>.log. Offsets not covered by
// any line are gaps.
type logLine struct {
	Start  int64                `json:"start"`
	End    int64                `json:"end"`
	Source seam.JobOutputSource `json:"source"`
	Data   []byte               `json:"data"` // base64: chunk edges can split a UTF-8 sequence
}

func logPath(target seam.JobTarget) string { return "jobs/" + string(target.JobID) + ".log" }

type Store struct {
	files      *filestore.Store
	placement  *jobfiles.Store
	jobs       seam.JobRepository
	rec        outputRecorder
	log        *slog.Logger
	appendLine func(string, any) error

	mu   sync.Mutex
	live map[seam.JobTarget]*capture
}

var _ seam.JobOutputRepository = (*Store)(nil)

// outputRecorder is what the job repository (internal/jobs.Store) adds to
// seam.JobRepository: the capture's coverage lives in the job file.
type outputRecorder interface {
	RecordOutput(context.Context, seam.JobTarget, seam.JobOutputCoverage) error
	OutputReserved(context.Context) (int64, int64, error)
	RetainedOutputRecords(context.Context) ([]seam.JobRecord, error)
	OutputLogPath(seam.JobTarget) (string, error)
}

// NewStore keeps the lines of a job's output in jobs/<id>.log under the data
// root of l's homes. The object store is not used: output is a plain log.
func NewStore(l *homes.Homes, _ objects.Store, jobs seam.JobRepository, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	var files *filestore.Store
	var placement *jobfiles.Store
	var appendLine func(string, any) error
	if l != nil {
		files = l.Files
		placement = l.Jobs
		if files != nil {
			appendLine = files.AppendJSONL
		}
	}
	rec, _ := jobs.(outputRecorder)
	return &Store{files: files, placement: placement, jobs: jobs, rec: rec, appendLine: appendLine, log: log.With("module", "jobs", "component", "output"), live: map[seam.JobTarget]*capture{}}
}

func validTarget(target seam.JobTarget) bool {
	return target.JobID != "" && target.JobAttemptID != ""
}

func sameIdentity(a, b seam.HostProcessIdentity) bool {
	return a.MachineID != "" && a.MachineID == b.MachineID && a.PID == b.PID && a.CreationToken != "" && a.CreationToken == b.CreationToken
}

func activeJob(record seam.JobRecord, owner seam.HostProcessIdentity) bool {
	if !sameIdentity(record.Owner, owner) || record.State == seam.JobTerminal {
		return false
	}
	return record.State == seam.JobAccepted || record.State == seam.JobStarting || record.State == seam.JobRunning
}

// seedQuota reads what the retained jobs have already reserved, once, so the
// global quota holds across restarts.
func (s *Store) seedQuota(ctx context.Context, quota *quotaOwner) error {
	err := quota.seed(ctx, func() (int64, int64, error) {
		for {
			if err := ctx.Err(); err != nil {
				return 0, 0, err
			}
			stamp := s.placement.RetainedStamp()
			if stamp.Epoch == "" {
				return 0, 0, outputErr(seam.CodeJobInvalid, "job output quota authority is unavailable")
			}
			bytes, chunks, err := s.rec.OutputReserved(ctx)
			var extraBytes, extraChunks int64
			if err == nil {
				extraBytes, extraChunks, err = s.unclosedReservations(ctx)
			}
			if s.placement.RetainedStamp() != stamp {
				continue
			}
			if err != nil {
				return 0, 0, err
			}
			bytes, chunks = bytes+extraBytes, chunks+extraChunks
			return bytes, chunks, nil
		}
	})
	if err != nil {
		s.log.Warn("job output quota initialization failed", "cause", err.Error(), "effect", "new capture refused until retained quota can be established")
	}
	return err
}

func (s *Store) Open(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobOutputCapture, error) {
	if !validTarget(target) {
		return nil, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	if s == nil || s.jobs == nil || s.rec == nil || s.files == nil || s.placement == nil {
		return nil, outputErr(seam.CodeJobInvalid, "job repository is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	finish, err := s.beginOutputOwner(ctx, target)
	if err != nil {
		return nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			finish()
		}
	}()
	finishCapture, err := beginOutputCapture(s.placement.AuthorityID(), target)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !transferred {
			finishCapture()
		}
	}()
	record, err := s.jobs.Get(ctx, target)
	if err != nil {
		return nil, err
	}
	if !activeJob(record, owner) {
		return nil, outputErr(seam.CodeJobDenied, "output owner is not active for this job")
	}
	if record.Output != nil {
		return nil, outputErr(seam.CodeJobConflict, "output capture was already opened")
	}
	quota, releaseQuota, err := retainOutputQuota(s.placement.AuthorityID())
	if err != nil {
		return nil, err
	}
	defer func() {
		if !transferred {
			releaseQuota()
		}
	}()
	if err = s.seedQuota(ctx, quota); err != nil {
		return nil, err
	}
	c := newCapture(s, target)
	c.quota = quota
	c.ownerDone = func() { releaseQuota(); finishCapture(); finish() }
	if err = s.rec.RecordOutput(ctx, target, c.row.coverage()); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.live[target] = c
	s.mu.Unlock()
	transferred = true
	go c.publishLoop()
	s.log.Info("job output capture opened", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "path", logPath(target))
	return c, nil
}

func (s *Store) liveCapture(target seam.JobTarget) *capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live[target]
}

// Abandon closes a capture whose process died with the previous Gormlin. The
// log is the only evidence left, so coverage is rebuilt from it with an
// unobserved tail.
func (s *Store) Abandon(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	finish, err := s.beginOutputOwner(ctx, target)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	defer finish()
	if !validTarget(target) {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	finishCapture, err := beginOutputCapture(s.placement.AuthorityID(), target)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	defer finishCapture()
	if s.liveCapture(target) != nil {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobConflict, "output capture is live in this process")
	}
	record, err := s.jobs.Get(ctx, target)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if record.Output == nil {
		row := captureRow{target: target}
		lines, err := s.fromLog(ctx, target, &row)
		if err != nil {
			return seam.JobOutputCoverage{}, err
		}
		if lines != 0 {
			return seam.JobOutputCoverage{}, outputErr(seam.CodeJobInvalid, "retained output exists without capture metadata")
		}
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobMissing, "output capture was not found")
	}
	row := rowFromCoverage(*record.Output)
	if hasOutputReason(row.lossReasons, lossUnconfirmed) {
		row.closed, row.unobservedTail, row.drainComplete = true, true, false
		row.addReason(lossUnobservedTail)
		if err = s.rec.RecordOutput(ctx, target, row.coverage()); err != nil {
			return seam.JobOutputCoverage{}, err
		}
		return row.coverage(), nil
	}
	lines, err := s.fromLog(ctx, target, &row)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if row.closed {
		return row.coverage(), nil
	}
	retained := row.retainedBytes
	row.closed, row.unobservedTail, row.drainComplete = true, true, false
	row.addReason(lossUnobservedTail)
	if err = s.rec.RecordOutput(ctx, target, row.coverage()); err != nil {
		return seam.JobOutputCoverage{}, err
	}
	s.log.Info("job output capture abandoned", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
		"path", logPath(target), "decision", "closed_with_unobserved_tail", "retained_bytes", retained, "lines", lines)
	return row.coverage(), nil
}
