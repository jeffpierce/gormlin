package conversation

import (
	"context"
	"fmt"
	"time"
)

// RestartInspection says what one restart classification read and how long it
// had: the retained transcript history it was pinned to, its deadline and the
// time it took.
type RestartInspection struct {
	TranscriptBytes int64
	Transcripts     int
	Deadline        time.Duration
	Elapsed         time.Duration
}

// A classification reads the whole retained transcript history a few times
// over, opening and syncing every transcript on each read. Measured: about
// 0.15 s per MiB of history and 5 ms per transcript for a whole
// classification, plus up to 0.4 ms per transcript to pin the history when
// the files are not cached. The deadline is ten times that estimate, at least
// 30 s, and never more than 2 minutes: a classification still reading after
// 2 minutes has stopped making progress, and a longer one would hold the
// restart backlog behind it.
const (
	restartInspectionFloor         = 30 * time.Second
	restartInspectionCap           = 2 * time.Minute
	restartInspectionPerMiB        = 1500 * time.Millisecond
	restartInspectionPerTranscript = 55 * time.Millisecond
)

// RestartInspectionBudget is the time a restart classification, and the
// delivery that follows it, is given for a retained history of bytes held in
// transcripts files.
func RestartInspectionBudget(bytes int64, transcripts int) time.Duration {
	bytes, transcripts = max(bytes, 0), max(transcripts, 0)
	estimate := time.Duration(bytes>>20)*restartInspectionPerMiB + time.Duration(transcripts)*restartInspectionPerTranscript
	return min(max(estimate, restartInspectionFloor), restartInspectionCap)
}

// ClassifyRestartCandidate pins the retained transcript history at one instant
// (on its first read of that history) and classifies the candidate against
// that instant, so appends made while it reads (the parent conversation may be
// in active use) cannot invalidate the read, and no line appended later can
// change its answer. It only reads; what it reports is acted on through the
// capture and publication owners, which deliver a result at most once. A
// nested call shares its caller's pin and deadline.
func (s *Store) ClassifyRestartCandidate(ctx context.Context, candidate ChildRestartCandidate) (ChildRestartCase, error) {
	start := time.Now()
	var inspection RestartInspection
	var holder *workReplayPinHolder
	if files, filesErr := s.archiveFiles(); filesErr == nil {
		nested := workReplayPinFor(ctx, files) != nil
		ctx, holder = withWorkReplayPin(ctx, files)
		if !nested {
			inspection.TranscriptBytes, inspection.Transcripts = retainedTranscriptSize(files)
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, RestartInspectionBudget(inspection.TranscriptBytes, inspection.Transcripts))
			defer cancel()
		}
	}
	if deadline, ok := ctx.Deadline(); ok {
		inspection.Deadline = deadline.Sub(start).Round(time.Millisecond)
	}
	c, err := s.classifyRestartCandidate(ctx, candidate)
	if holder != nil {
		if pin := holder.current(); pin != nil {
			inspection.TranscriptBytes, inspection.Transcripts = pin.bytes, len(pin.byID)
		}
	}
	inspection.Elapsed = time.Since(start)
	c.Inspection = inspection
	return c, err
}

// RestartReviewError marks a restart classification no retry can change: the
// child's retained history needs a person to reconcile it. The child stays
// interrupted for review; reading its history again only repeats the answer.
type RestartReviewError struct{ cause error }

func (e RestartReviewError) Error() string { return e.cause.Error() }
func (e RestartReviewError) Unwrap() error { return e.cause }

// PinRetainedHistory returns ctx under which retained-history reads made by
// one restart delivery share one pinned instant (made on the first read), so
// appends elsewhere do not fail them. Only restart delivery asks for it.
func (s *Store) PinRetainedHistory(ctx context.Context) context.Context {
	if files, err := s.archiveFiles(); err == nil {
		ctx, _ = withWorkReplayPin(ctx, files)
	}
	return ctx
}

// RetainedHistoryVersion changes whenever a transcript or a retained job of
// this profile is written in this process. A restart classification that was
// held can only change its answer after such a write, so a held child is read
// again only when this has moved.
func (s *Store) RetainedHistoryVersion() string {
	transcripts := uint64(0)
	if files, err := s.archiveFiles(); err == nil {
		transcripts, _ = transcriptEpochSnapshot(files)
	}
	jobs := s.homes.Jobs.RetainedStamp()
	return fmt.Sprintf("%d/%s/%d", transcripts, jobs.Epoch, jobs.Revision)
}
