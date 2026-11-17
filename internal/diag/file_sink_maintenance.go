package diag

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// maintenanceRetry is how soon maintenance runs again while the active file
// is unavailable or a rotation or retention step failed.
const maintenanceRetry = time.Minute

// earliestAgeOut is the first moment a segment that is still kept passes
// maxAge and is pruned; zero when none is kept.
func earliestAgeOut(segments []LogSegment, removed map[string]bool, maxAge time.Duration) time.Time {
	var next time.Time
	for _, segment := range segments {
		if removed[segment.Path] {
			continue
		}
		// Pruned once now.Sub(End) > maxAge; the timer fires just after.
		at := segment.End.Add(maxAge).Add(time.Millisecond)
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next
}

// maintenanceDue is the next moment the sink must act with no record
// arriving: a failed step's retry, or the moment the oldest kept segment
// passes the age limit. Zero when neither applies. Consumer goroutine only.
func (s *FileSink) maintenanceDue(now time.Time) time.Time {
	if s.file == nil || s.hasOperationError("reopen", "rotation", "retention") {
		return now.Add(maintenanceRetry)
	}
	if !s.nextAgeOut.IsZero() && !s.nextAgeOut.After(now) {
		// A segment past the limit that pruning did not remove is retried,
		// never run in a loop.
		return now.Add(maintenanceRetry)
	}
	return s.nextAgeOut
}

// armMaintenance keeps the alarm at the earliest moment maintenance is due.
// An earlier arming is kept: it runs maintenance once and arms again.
func (s *FileSink) armMaintenance(due *statewatch.Alarm) {
	want := s.maintenanceDue(time.Now())
	if want.IsZero() {
		due.Stop()
		return
	}
	if at, armed := due.Armed(); !armed || want.Before(at) {
		due.At(want)
	}
}

func (s *FileSink) hasOperationError(operations ...string) bool {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	for _, operation := range operations {
		if s.runtimeErrors[operation] != nil {
			return true
		}
	}
	return false
}

// writeMaintenanceReceipt states, once per sink, what wakes its writer.
func (s *FileSink) writeMaintenanceReceipt() {
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "diag.log.writer_started", 0)
	record.AddAttrs(
		slog.String("module", "diag"),
		slog.Bool("receipt", true),
		slog.String("wakes_on", "a record to write; the moment the oldest kept log segment passes the age limit; a failed reopen, rotation or retention step's one-minute retry"),
	)
	if err := s.currentHandler().Handle(context.Background(), record); err != nil {
		s.noteWriteError(err)
	} else {
		s.reportWriteRecovery()
	}
	s.rotateIfNeeded()
}
