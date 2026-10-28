package conversation

import (
	"context"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UsageAttemptSource is the usage store's in-process attempt book. It owns
// attempt attribution and projection; conversation reads it, never copies it.
type UsageAttemptSource interface {
	AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error)
	AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error)
}

var usageSource struct {
	mu     sync.Mutex
	source UsageAttemptSource
}

// SetUsageAttemptSource installs the usage store before the store is shared.
func (s *Store) SetUsageAttemptSource(source UsageAttemptSource) {
	usageSource.mu.Lock()
	usageSource.source = source
	usageSource.mu.Unlock()
}

// usageAttemptViews returns the usage attempts of an operation (one attempt
// when attemptID is set) from the usage store.
func usageAttemptViews(ctx context.Context, operationID, attemptID seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	usageSource.mu.Lock()
	source := usageSource.source
	usageSource.mu.Unlock()
	if source == nil {
		return nil, fmt.Errorf("conversation: usage attempts of %s: no usage attempt source installed (host calls Store.SetUsageAttemptSource)", operationID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if attemptID == "" {
		return source.AttemptsByOperation(ctx, operationID)
	}
	views, err := source.AttemptsByID(ctx, []seam.OpaqueID{attemptID})
	if err != nil {
		return nil, err
	}
	out := views[:0]
	for _, v := range views {
		if v.Attribution.OperationID == operationID {
			out = append(out, v)
		}
	}
	return out, nil
}

// joinAssistantOperations maps a committed pair's generation to the operation
// that answered it, from the conversation's transcript lines.
func joinAssistantOperations(ctx context.Context, conversationID string) (map[int64]seam.OpaqueID, error) {
	files := defaultTranscriptFiles()
	if files == nil {
		return nil, fmt.Errorf("conversation: assistant operations of %s: transcript files are not open", conversationID)
	}
	messages, err := files.Messages(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	out := map[int64]seam.OpaqueID{}
	for _, m := range messages {
		if m.Role == "assistant" && m.OperationID != "" {
			out[m.Generation] = seam.OpaqueID(m.OperationID)
		}
	}
	return out, nil
}

// joinLiveControlQueue reads a delivered Steer command's queue link.
func joinLiveControlQueue(_ context.Context, commandID seam.OpaqueID) (queueSequence uint64, boundary string, deliveryAttempt seam.OpaqueID, err error) {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := f.live[commandID]
	if rec == nil {
		return 0, "", "", admissionProtocol("working_turn_control_missing", "The working-turn control command is unavailable.")
	}
	if rec.cmd.Result == nil || rec.cmd.Result.SteerDelivery == nil {
		return 0, "", "", admissionProtocol("working_turn_control_link", "The working-turn control command has no recorded steer delivery.")
	}
	d := rec.cmd.Result.SteerDelivery
	return d.QueueSequence, d.Boundary, d.DeliveryUsageAttemptID, nil
}

// joinPendingOperationCandidates lists settled operations whose outcome is
// still unsettled work (held/uncertain), for the global work count.
func joinPendingOperationCandidates(_ context.Context) ([]globalWorkCandidate, error) {
	var out []globalWorkCandidate
	for _, in := range intentsWhere(func(in *dispatchIntent) bool { return !in.Active && unsettledOperationState(in.State) }) {
		out = append(out, globalWorkCandidate{operation: seam.OpaqueID(in.OperationID), conversation: seam.OpaqueID(in.ConversationID),
			agent: in.Accepted.StandingAgentID, state: in.State})
	}
	return out, nil
}

// joinActiveDispatchCandidates lists active dispatches with the executor
// endpoint each is attributed to: a policy hold's claim when one exists,
// otherwise the accepted origin endpoint.
func joinActiveDispatchCandidates(_ context.Context) ([]globalWorkCandidate, error) {
	var out []globalWorkCandidate
	for _, in := range intentsWhere(func(in *dispatchIntent) bool { return in.Active }) {
		operation := seam.OpaqueID(in.OperationID)
		endpoint := in.Origin.Endpoint
		if claimed, ok := policyClaimedEndpoint(operation); ok {
			if !validPolicyExecutorEndpoint(endpoint) || claimed.PrincipalID != endpoint.PrincipalID {
				return nil, fmt.Errorf("global work operation %s executor qualification failed: %w", operation,
					policyParkMalformed("global_work_executor_provenance_mismatch", nil))
			}
			endpoint = claimed
		}
		out = append(out, globalWorkCandidate{operation: operation, conversation: seam.OpaqueID(in.ConversationID),
			agent: in.Accepted.StandingAgentID, state: in.State, endpoint: endpoint})
	}
	return out, nil
}
