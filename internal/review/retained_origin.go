package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedWorkerQualifier proves a retained worker identity from the DAG run's
// own jobs file, without the process-memory invocation chain.
type retainedWorkerQualifier interface {
	QualifyRetainedWorker(ctx context.Context, id seam.DAGWorkerIdentity, reviewOnly bool) (seam.DAGWorkerTarget, error)
}

// isProcessMiss reports a typed "this process never held that" read: the
// dispatch journal, work origins and inbox are process memory, so after a
// restart they miss for work that the review and DAG homes still retain.
func isProcessMiss(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}

// operationLive reports whether this process still holds the operation's
// accepted dispatch. It is the one decision point between qualifying against
// the live invocation chain and qualifying the retained identity from the
// durable DAG record; the choice is logged.
func (s *Store) operationLive(ctx context.Context, op seam.OpaqueID) bool {
	_, _, _, err := joinDispatchEvidence(ctx, op)
	live := err == nil || !isProcessMiss(err)
	s.log.DebugContext(ctx, "review.origin.route", "module", "review", "operation_id", op, "live", live)
	return live
}

// qualifyDAGOrigin qualifies a worker identity with the DAG: against the live
// invocation chain when this process accepted the operation, otherwise from
// the run's durable attempt admission.
func (s *Store) qualifyDAGOrigin(ctx context.Context, id seam.DAGWorkerIdentity, reviewOnly bool) (seam.DAGWorkerTarget, error) {
	if s.workers == nil {
		return seam.DAGWorkerTarget{}, errors.New("review: DAG worker authority is unavailable")
	}
	if retained, ok := s.workers.(retainedWorkerQualifier); ok && !s.operationLive(ctx, id.OperationID) {
		return retained.QualifyRetainedWorker(ctx, id, reviewOnly)
	}
	if reviewOnly {
		qualifier, ok := s.workers.(reviewOriginQualifier)
		if !ok {
			return seam.DAGWorkerTarget{}, errors.New("review: DAG review origin authority is unavailable")
		}
		return qualifier.QualifyReviewOrigin(ctx, id)
	}
	return s.workers.QualifyWorkerTarget(ctx, id)
}
