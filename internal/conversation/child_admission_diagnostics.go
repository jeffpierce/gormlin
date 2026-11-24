package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Snapshot elapsed time before the notification flush. The flush can run much
// later, after the outer admission owner releases its fences.
func (s *Store) noteChildPersistence(ctx context.Context, child seam.ChildAdmission, stage string, elapsed time.Duration, cause string, fields ...any) {
	args := []any{"module", "conversation", "work_origin_id", safeLogID(child.WorkOriginID),
		"stage", stage, "elapsed_ms", elapsed.Milliseconds(), "cause", cause}
	if upstream := child.Upstream; upstream != nil {
		args = append(args, "run_id", safeLogID(upstream.RunID), "task_id", safeLogID(upstream.TaskID), "attempt_id", safeLogID(upstream.AttemptID))
	}
	args = append(args, fields...)
	finishAfterStateNotifications(ctx, func() {
		s.log.Info("conversation.child.persistence", args...)
	})
}

func childPersistenceCause(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "context_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return admissionErrorCause(err)
	}
}
