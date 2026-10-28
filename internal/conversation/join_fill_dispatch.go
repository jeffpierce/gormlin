package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Join stubs owned by the dispatch join agent.

func readDispatchFacts(_ context.Context, op seam.OpaqueID) (dispatchFacts, error) {
	return dispatchFacts{}, joinNeed("dispatch facts of operation "+string(op), "conv-native")
}

// runningDispatchOf names the operation currently running in a conversation.
func runningDispatchOf(_ context.Context, conversation seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinNeed("the running operation of conversation "+string(conversation), "conv-native")
}

// conversationActivityCounts counts dispatches, operations and unsettled work.
func conversationActivityCounts(_ context.Context, conversation seam.OpaqueID) (dispatches, operations, unsettled int, err error) {
	return 0, 0, 0, joinNeed("operation counts of conversation "+string(conversation), "conv-native")
}

// settleInactiveWorkOperation settles a work-origin operation the host no
// longer runs as interrupted.
func settleInactiveWorkOperation(_ context.Context, s *Store, op string) error {
	return joinNeed("settling interrupted work operation "+op, "conv-native")
}

// activeDispatchFor reports whether a dispatch is in flight for the conversation.
func activeDispatchFor(_ context.Context, conversationID seam.OpaqueID) (bool, error) {
	return false, joinNeed("in-flight dispatch lookup for "+string(conversationID), "dispatch leaf")
}

// dispatchStateOf reports an operation's dispatch: whether it is active and the
// execution mode it was accepted with. found is false when none was admitted.
func dispatchStateOf(_ context.Context, operationID seam.OpaqueID) (active bool, mode string, found bool, err error) {
	return false, "", false, joinNeed("dispatch state of "+string(operationID), "dispatch leaf")
}

// usageAttemptViews returns the usage attempts of an operation (one attempt
// when attemptID is set) from the usage log.
func usageAttemptViews(_ context.Context, operationID, attemptID seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, joinNeed("usage attempts of "+string(operationID), "usage leaf")
}

// acceptedDispatchOf returns the accepted record of an operation.
func acceptedDispatchOf(_ context.Context, operationID seam.OpaqueID) (seam.Accepted, error) {
	return seam.Accepted{}, joinNeed("accepted dispatch of "+string(operationID), "dispatch leaf")
}

// abandonDispatch marks an operation's dispatch abandoned-unknown and inactive.
func abandonDispatch(_ context.Context, operationID seam.OpaqueID, headID seam.OpaqueID, generation int, _ string) error {
	return joinNeed("abandon dispatch "+string(operationID), "dispatch leaf")
}

// joinDispatchIntent: the in-process dispatch record of an operation.
func joinDispatchIntent(_ context.Context, _ seam.OpaqueID) (dispatchIntentView, bool, error) {
	return dispatchIntentView{}, false, joinNeeds("an operation's dispatch record")
}

// joinCompetingActiveDispatches: active dispatches on a conversation other than one.
func joinCompetingActiveDispatches(_ context.Context, _, _ seam.OpaqueID) (int, error) {
	return 0, joinNeeds("competing active dispatches on a conversation")
}

// joinAbandonDispatch: mark an active dispatch abandoned_unknown at its head.
func joinAbandonDispatch(_ context.Context, _, _ seam.OpaqueID, _ int, _ time.Time) error {
	return joinNeeds("abandoning an active dispatch after an owner release")
}

// joinEndpointHasAcceptedWork: whether an endpoint incarnation already owns accepted work.
func joinEndpointHasAcceptedWork(_ context.Context, _ seam.SurfaceEndpoint) (bool, error) {
	return false, joinNeeds("whether an endpoint has accepted work")
}

// joinNativeAbandonForSource: the latest native abandon action reply for a source operation.
func joinNativeAbandonForSource(_ context.Context, _ seam.OpaqueID) (raw, receiptID string, found bool, err error) {
	return "", "", false, joinNeeds("the native abandon action of a source operation")
}

// requireNoSiblingDispatch must fail with a conversation-busy error when any
// other accepted operation is active in the conversation. Needs the in-process
// dispatch registry.
func requireNoSiblingDispatch(_ context.Context, conversation, operation seam.OpaqueID) error {
	return fmt.Errorf("conversation: join needed: in-process dispatch registry cannot yet tell whether another operation owns conversation %s (retiring %s)", conversation, operation)
}

// removeInboxWorkingTurn must delete the unconsumed tool-round working turn
// (operation, sequence) that an inbox item prepared. Needs the working-turn
// owner's in-process store.
func removeInboxWorkingTurn(_ context.Context, operation seam.OpaqueID, sequence uint64) error {
	return fmt.Errorf("conversation: join needed: working-turn store cannot yet remove sequence %d of operation %s", sequence, operation)
}

// joinCommandAdmitted reports whether a command id already belongs to a
// dispatch, operation or conversation action.
func joinCommandAdmitted(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinMissing("the in-process command-id lookup over dispatches, operations and actions")
}

// joinCommandTaken reports whether a plan/stop command id is used by another
// action (child stops, child results, conversation actions, dispatches).
func joinCommandTaken(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinMissing("the child-stop, dispatch and action command-id lookup")
}

// joinActiveDispatch reports the active dispatch reservation of a conversation.
func joinActiveDispatch(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinMissing("the in-process active-dispatch lookup by conversation")
}

// joinAdmitDispatch records an accepted dispatch (the former dispatch_intents row).
func joinAdmitDispatch(_ context.Context, _ seam.SendCommand, _ seam.Accepted, _ seam.AcceptedOrigin, _ seam.SurfaceEndpoint) error {
	return joinMissing("in-process dispatch admission")
}

// joinOperationState returns an operation's state and terminal time.
func joinOperationState(_ context.Context, _ seam.OpaqueID) (state string, terminalAt *time.Time, known bool, err error) {
	return "", nil, false, joinMissing("the in-process operation state lookup")
}

// joinAcceptedTimes lists accepted dispatch times for a conversation.
func joinAcceptedTimes(_ context.Context, _ seam.OpaqueID) ([]time.Time, error) {
	return nil, joinMissing("the accepted-dispatch times for a conversation")
}

// joinDispatch reads an accepted dispatch by operation id.
func joinDispatch(_ context.Context, _ seam.OpaqueID) (joinDispatchRecord, bool, error) {
	return joinDispatchRecord{}, false, joinMissing("the in-process dispatch lookup by operation id")
}

// joinAssistantOperations maps a user message's generation to the operation that answered it.
func joinAssistantOperations(_ context.Context, _ string) (map[int64]seam.OpaqueID, error) {
	return nil, joinMissing("the conversation's assistant operation index")
}

// joinLiveControlQueue reads a delivered Steer command's queue link.
func joinLiveControlQueue(_ context.Context, _ seam.OpaqueID) (queueSequence uint64, boundary string, deliveryAttempt seam.OpaqueID, err error) {
	return 0, "", "", joinMissing("the live-control command queue link")
}

// joinPendingOperationCandidates lists operations pending/accepted/held/uncertain
// that have no active dispatch, for the global work count.
func joinPendingOperationCandidates(_ context.Context) ([]globalWorkCandidate, error) {
	return nil, joinMissing("the in-process non-dispatch pending operations")
}

// joinActiveDispatchCandidates lists active dispatches with the executor
// endpoint each is attributed to, for the global work count.
func joinActiveDispatchCandidates(_ context.Context) ([]globalWorkCandidate, error) {
	return nil, joinMissing("the in-process active dispatches with executor endpoints")
}
