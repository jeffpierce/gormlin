package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Wave B conv-work: reads of state owned by other conversation leaves (the
// principal, dispatches and operations, rollovers, heads, live control,
// attachments). Each helper names what the join must provide in process; none
// of them guesses a value. The join replaces each body with the owner's reader.

func joinMissing(what string) error {
	return fmt.Errorf("conversation: join needs %s (wave B conv-work)", what)
}

// joinPrincipalID is the single conversation principal.
func joinPrincipalID(_ context.Context) (seam.OpaqueID, error) {
	return "", joinMissing("the in-process conversation principal id")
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

// joinRouteModelChoice reads a conversation's saved route/model choice.
func joinRouteModelChoice(_ context.Context, _ seam.OpaqueID) (seam.RouteModelIntent, bool, error) {
	return seam.RouteModelIntent{}, false, joinMissing("the conversation's route-model choice reader")
}

// joinRolloverCommandBySource finds the context rollover started from an operation.
func joinRolloverCommandBySource(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinMissing("the context-rollover lookup by source operation")
}

// joinRolloverByPredecessor finds the rollover leaving a conversation.
func joinRolloverByPredecessor(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinMissing("the context-rollover lookup by predecessor conversation")
}

// joinHeadRetained reports whether the exact head and generation exist.
func joinHeadRetained(_ context.Context, _ seam.ConversationCoordinate) (bool, error) {
	return false, joinMissing("the retained conversation-head lookup")
}

// joinLatestHead returns the newest head of a conversation.
func joinLatestHead(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, int, error) {
	return "", 0, joinMissing("the latest conversation-head lookup")
}

// joinStandingAgent returns the standing agent owning a conversation.
func joinStandingAgent(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, error) {
	return "", joinMissing("the conversation owner lookup")
}

// joinOperationState returns an operation's state and terminal time.
func joinOperationState(_ context.Context, _ seam.OpaqueID) (state string, terminalAt *time.Time, known bool, err error) {
	return "", nil, false, joinMissing("the in-process operation state lookup")
}

// joinAcceptedTimes lists accepted dispatch times for a conversation.
func joinAcceptedTimes(_ context.Context, _ seam.OpaqueID) ([]time.Time, error) {
	return nil, joinMissing("the accepted-dispatch times for a conversation")
}

// joinDispatchRecord is the in-process dispatch an invocation belongs to.
type joinDispatchRecord struct {
	State           string
	Active          bool
	EffectStartedAt *time.Time
	TerminalAt      *time.Time
	Origin          *seam.AcceptedOrigin
	Endpoint        seam.SurfaceEndpoint
	Command         seam.SendCommand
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

// joinFrameDelivery fans a newly appended frame out to live attachments.
// appendCanonicalFrameTx calls it after recording the frame in work.frames.
// The journal leaf's frame store and work.frames must become one store.
func joinFrameDelivery(_ context.Context, _ seam.ConversationFrame) error {
	return joinMissing("frame delivery to live attachments")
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

// workingTurnFrameCoverage reports, for an operation, the newest stream-frame
// sequence captured by its assistant working turns and how many assistant
// turns carry no coverage. The interrupted-turn recovery reads it where it used
// to query source_frame_sequence.
func workingTurnFrameCoverage(operation seam.OpaqueID) (maxSequence int64, uncovered int) {
	work.mu.Lock()
	defer work.mu.Unlock()
	maxSequence = -1
	for _, item := range work.turns[operation] {
		if item.turn.Role != seam.WorkingTurnAssistant {
			continue
		}
		if item.frameCutoff < 0 {
			uncovered++
		} else if item.frameCutoff > maxSequence {
			maxSequence = item.frameCutoff
		}
	}
	return maxSequence, uncovered
}
