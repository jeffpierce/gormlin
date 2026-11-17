// Package jobs is the command-job lifecycle authority. Each job is one file,
// jobs/<job_id>.json, written through internal/jobfiles with kind "command";
// its body is the job record (command, producer, outcome, output coverage)
// and, for a foreground job, its waiter (the parent to tell when a detached
// job ends). Control actions and the pending result delivery of a detached
// job are in-process state that ends when Gormlin exits. The Store contains no
// process handles and never performs an OS operation.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Kind is the jobfiles kind of every file this package owns.
const Kind = "command"

// body is the "body" of a command job file.
type body struct {
	Record seam.JobRecord  `json:"record"`
	Waiter *seam.JobWaiter `json:"waiter,omitempty"`
	// Exact envelope returned by the last read, for control-write comparison.
	retained *jobfiles.Job
	// The host qualified producer and parent together before foreground admission.
	SourceQualified bool                        `json:"source_qualified,omitempty"`
	Delivery        *seam.JobResultOutboxRecord `json:"result_delivery,omitempty"`
	DeliveryEpoch   seam.OpaqueID               `json:"result_delivery_epoch,omitempty"`
	// Last admission, committed with the job state, settles a prepared journal record after interruption.
	ActionAnchor *seam.JobAction `json:"action_anchor,omitempty"`
}

// Store serializes every read-modify-write of a command job file under mu.
type Store struct {
	files *filestore.Store
	jobs  *jobfiles.Store
	log   *slog.Logger

	mu            sync.Mutex
	notifications []func()                                      // guarded by mu; flushed only after owner locks release
	active        map[seam.JobTarget]struct{}                   // non-terminal jobs this process knows of
	actions       map[seam.JobTarget][]seam.JobAction           // control progress, in-process only
	outbox        map[seam.OpaqueID]*seam.JobResultOutboxRecord // pending result deliveries, in-process only
	outboxByJob   map[seam.JobTarget]seam.OpaqueID
	rebuildMu     sync.Mutex
	rebuildAt     int
	observerMu    sync.RWMutex
	committed     ResultCommitted
	deliveryEpoch seam.OpaqueID
	queued        resultObservers // told when a result enters the outbox (outbox_signal.go)

	skipped sync.Map // job id to the last decode error logged for it
}

var _ seam.JobRepository = (*Store)(nil)

// NewStore binds the command-job lifecycle to the homes of l: job files under
// jobs/ through the jobs home.
func NewStore(l *homes.Homes, log *slog.Logger) *Store {
	if l == nil {
		return newStore(nil, nil, log)
	}
	h := l
	return newStore(h.Files, h.Jobs, log)
}

func newStore(files *filestore.Store, jobs *jobfiles.Store, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{
		files: files, jobs: jobs, log: log.With("module", "jobs"),
		active:  map[seam.JobTarget]struct{}{},
		actions: map[seam.JobTarget][]seam.JobAction{},
		outbox:  map[seam.OpaqueID]*seam.JobResultOutboxRecord{}, outboxByJob: map[seam.JobTarget]seam.OpaqueID{},
		deliveryEpoch: seam.NewOpaqueID(),
	}
}

// load reads the job file of target. The caller holds mu.
func (s *Store) load(target seam.JobTarget) (body, error) {
	if s == nil || s.jobs == nil {
		return body{}, jobErr(seam.CodeJobInvalid, "job files are unavailable")
	}
	job, err := s.jobs.Read(string(target.JobID))
	if jobfiles.IsMissing(err) {
		return body{}, jobErr(seam.CodeJobMissing, "job target was not found")
	}
	if err != nil {
		return body{}, storeErr("read job file", err)
	}
	return decodeBody(job, target)
}

func decodeBody(job jobfiles.Job, target seam.JobTarget) (body, error) {
	var b body
	if job.Kind != Kind {
		return b, jobErr(seam.CodeJobMissing, "job target was not found")
	}
	if err := json.Unmarshal(job.Body, &b); err != nil {
		return b, storeErr("decode job file", err)
	}
	if b.Record.JobID != seam.OpaqueID(job.ID) || (target.JobAttemptID != "" && b.Record.JobAttemptID != target.JobAttemptID) {
		return b, jobErr(seam.CodeJobMissing, "job target was not found")
	}
	b.retained = &job
	return b, nil
}

// save replaces the job file with b. The envelope state is derived from the
// record here and nowhere else. The caller holds mu.
// saveMutation is used only while the exact job mutation admission and Store
// lock are held; its notification is delivered by unlockMutation.
func (s *Store) saveMutation(b body) error {
	return s.writeBody(b, false, true)
}

func (s *Store) saveNew(b body) error {
	return s.writeBody(b, true, true)
}

func jobFromBody(b body) (jobfiles.Job, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return jobfiles.Job{}, storeErr("encode job file", err)
	}
	r := b.Record
	state, cause := jobfiles.StateRunning, ""
	if r.State == seam.JobTerminal {
		cause = r.ReasonCode
		switch r.Outcome {
		case seam.JobSucceeded:
			state, cause = jobfiles.StateDone, ""
		case seam.JobFailed:
			state = jobfiles.StateFailed
		case seam.JobCancelled:
			state = jobfiles.StateCancelled
		default:
			state = jobfiles.StateInterrupted
		}
	}
	job := jobfiles.Job{
		ID: string(r.JobID), Kind: Kind, Title: commandTitle(r.Command), State: state, Cause: cause,
		Owner:     jobfiles.Owner{ConversationID: string(r.Producer.ConversationID), StandingAgentID: string(r.Producer.StandingAgentID)},
		CreatedAt: r.CreatedAt, Body: raw,
	}
	return job, nil
}

func (s *Store) writeBody(b body, onlyAbsent, deferred bool) error {
	job, err := jobFromBody(b)
	if err != nil {
		return err
	}
	if !deferred {
		return storeErr("write job file", s.jobs.Write(job))
	}
	var notify func()
	defer func() {
		if notify != nil {
			s.afterMutation(notify)
		}
	}()
	if onlyAbsent {
		var created bool
		created, err = s.jobs.WriteIfAbsentDeferred(job, &notify)
		if err == nil && !created {
			return jobErr(seam.CodeJobConflict, "job identity is already retained")
		}
	} else {
		err = s.jobs.WriteDeferred(job, &notify)
	}
	return storeErr("write job file", err)
}

// all returns every readable command job, oldest first. Unreadable files are
// logged by jobfiles or here and skipped.
func (s *Store) all() ([]body, error) {
	files, err := s.jobs.List(Kind)
	if err != nil {
		return nil, storeErr("list job files", err)
	}
	out := make([]body, 0, len(files))
	for _, job := range files {
		b, err := decodeBody(job, seam.JobTarget{})
		if err != nil {
			if prior, seen := s.skipped.Swap(job.ID, err.Error()); seen && prior == err.Error() {
				s.log.Debug("command job file still skipped", "job_id", job.ID, "error", err.Error())
			} else {
				s.log.Error("command job file skipped", "job_id", job.ID, "decision", "skip", "error", err.Error(), "effect", "job hidden from Jobs until the file is fixed")
			}
			continue
		}
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Record, out[j].Record
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.JobID < b.JobID
	})
	return out, nil
}

func (s *Store) logState(record seam.JobRecord, event string) {
	s.afterMutation(func() {
		s.log.Info("job lifecycle", "event", event,
			"job_id", record.JobID, "job_attempt_id", record.JobAttemptID,
			"principal_id", record.Producer.PrincipalID, "host_id", record.Producer.HostID,
			"state", record.State, "outcome", record.Outcome, "control_revision", record.ControlRevision)
	})
}

// RecordOutput is the only writer of JobRecord.Output.
func (s *Store) RecordOutput(ctx context.Context, target seam.JobTarget, coverage seam.JobOutputCoverage) error {
	if err := validateTarget(target); err != nil {
		return err
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	b, err := s.load(target)
	if err != nil {
		return err
	}
	if coverage.JobTarget != target || coverage.ReservedBytes < 0 || coverage.ReservedChunks < 0 ||
		coverage.RetainedBytes < 0 || coverage.ReservedBytes > seam.JobOutputPerJobBytes ||
		coverage.ReservedChunks > seam.JobOutputPerJobChunks || coverage.RetainedBytes > coverage.ReservedBytes {
		return jobErr(seam.CodeJobInvalid, "output coverage identity or accounting is invalid")
	}
	if prior := b.Record.Output; prior != nil && (coverage.ReservedBytes < prior.ReservedBytes ||
		coverage.ReservedChunks < prior.ReservedChunks || coverage.RetainedBytes < prior.RetainedBytes) {
		return jobErr(seam.CodeJobConflict, "output coverage is older than the retained reservation; reconcile the exact capture")
	}
	b.Record.Output = &coverage
	if err := s.saveMutation(b); err != nil {
		return err
	}
	s.afterMutation(func() {
		s.log.Info("job output coverage recorded", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
			"durable_through", coverage.DurableThrough, "retained_bytes", coverage.RetainedBytes,
			"dropped_bytes", coverage.DroppedBytes, "closed", coverage.Closed, "loss_reasons", coverage.LossReasons)
	})
	return nil
}

// OutputReserved sums what every retained command job has reserved.
func (s *Store) OutputReserved(context.Context) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.retainedBodies()
	if err != nil {
		return 0, 0, err
	}
	var bytes, chunks int64
	for _, b := range jobs {
		if out := b.Record.Output; out != nil {
			bytes += out.ReservedBytes
			chunks += out.ReservedChunks
		}
	}
	return bytes, chunks, nil
}

func storeErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var typed *Error
	if errors.As(err, &typed) {
		return err
	}
	return &Error{Code: seam.CodeJobInvalid, Message: op + " failed", cause: err}
}
