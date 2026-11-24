package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) recheckNativeRecoveryRetry(ctx context.Context, run *runDoc, task *taskDoc, receipt *seam.DAGNativeAbandonRetryReceipt, wt *worktreeDoc) error {
	if receipt == nil {
		return nil
	}
	attempt := run.currentAttempt(task)
	if attempt == nil || attempt.ID != receipt.SourceAttemptID {
		err := retrySourceLive()
		return errors.Join(err, s.discardWorktree(ctx, run, wt, err))
	}
	source, err := s.localRetrySource(ctx, attempt.WorkOriginID)
	if err == nil && (source.OperationID != receipt.SourceOperationID || source.ReceiptID != receipt.AbandonReceiptID) {
		err = retrySourceLive()
	}
	if err != nil {
		return errors.Join(err, s.discardWorktree(ctx, run, wt, err))
	}
	return nil
}

// localRetrySource looks at the exact current origin selected by DAG. An
// abandoned dispatch can be retried only after its local release finished,
// while no other invocation owns that conversation and no result is known.
func (s *Store) localRetrySource(ctx context.Context, origin seam.OpaqueID) (seam.ChildResultSource, error) {
	if origin == "" {
		return seam.ChildResultSource{}, nil
	}
	present, err := s.conversations.WorkInvocationPresence(origin)
	if err != nil || !present {
		return seam.ChildResultSource{}, err
	}
	latest, err := s.conversations.ReadLatestQualifiedWorkInvocation(ctx, origin)
	if err != nil {
		return seam.ChildResultSource{}, err
	}
	invocation := latest.Invocation
	if invocation.State != "abandoned_unobserved" {
		return seam.ChildResultSource{}, nil
	}
	operation, conversation := invocation.Accepted.OperationID, invocation.Accepted.ConversationID
	if invocation.Active || s.conversations.OtherActiveDispatch(conversation, operation) {
		return seam.ChildResultSource{}, retrySourceLive()
	}
	if invocation.Result != nil || s.conversations.OperationHasResult(operation) {
		return seam.ChildResultSource{}, held("local_retry_terminal", "The original worker has a provider result. Check its outcome before retrying.")
	}
	source, found := s.conversations.LocalAbandonmentSource(operation)
	if !found {
		return seam.ChildResultSource{}, held("local_retry_release_pending", "The local release has not finished. Check the original request before retrying.")
	}
	return source, nil
}

func (s *Store) qualifyNativeRecoveryRetry(ctx context.Context, a *attemptDoc, invocation *seam.WorkerRecoveryInvocation) (*seam.DAGNativeAbandonRetryReceipt, error) {
	source, err := s.localRetrySource(ctx, a.WorkOriginID)
	if err != nil {
		return nil, err
	}
	if source.Kind != "native_local_abandon" {
		return nil, held("native_retry_source", "The current task does not have an abandoned native request.")
	}
	return &seam.DAGNativeAbandonRetryReceipt{Recovery: invocation, SourceAttemptID: a.ID, SourceOperationID: source.OperationID, AbandonReceiptID: source.ReceiptID, AcknowledgeUnknownOutcome: true}, nil
}
