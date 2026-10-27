package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Everything here is state that another conversation leaf owns and that the
// child/orphan/worker files used to read with their own SQL. Each stub fails
// at the point of cause; the join replaces it with a call into the owner's
// new home (transcript lines, in-process dispatch state, rollover state).

func joinNeeds(what string) error {
	return fmt.Errorf("conv-child join needed: %s", what)
}

// joinCurrentPrincipal: the host's single principal id (was conversation_principals).
func joinCurrentPrincipal(_ context.Context) (seam.OpaqueID, error) {
	return "", joinNeeds("the host principal id")
}

// joinStandingAgentExists: nil when the standing agent is defined (was standing_agents).
func joinStandingAgentExists(_ context.Context, _ seam.OpaqueID) error {
	return joinNeeds("standing agent existence")
}

// joinConversationRoot: root conversation id of a conversation (was conversation_metadata).
func joinConversationRoot(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, error) {
	return "", joinNeeds("a conversation's root conversation id")
}

// joinSetChildLineage: write root/parent/branch-head facts onto a new child
// conversation (was UPDATE conversation_metadata).
func joinSetChildLineage(_ context.Context, _, _, _, _ seam.OpaqueID) error {
	return joinNeeds("writing a child conversation's root, parent and branch head")
}

// joinConversationStandingAgent: standing agent of a conversation (was conversations).
func joinConversationStandingAgent(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, error) {
	return "", joinNeeds("a conversation's standing agent")
}

// joinConversationMeta: title, metadata revision and parent of a conversation.
func joinConversationMeta(_ context.Context, _ seam.OpaqueID) (string, int64, string, error) {
	return "", 0, "", joinNeeds("a conversation's title, metadata revision and parent")
}

// joinSetChildWorkspace: seed a fresh child's workspace selection.
func joinSetChildWorkspace(_ context.Context, _ seam.OpaqueID, _ string) error {
	return joinNeeds("seeding a fresh child's workspace path")
}

// joinCommittedRolloverCommands: command ids of committed context rollovers,
// oldest first (was conversation_context_rollovers).
func joinCommittedRolloverCommands(_ context.Context) ([]seam.OpaqueID, error) {
	return nil, joinNeeds("the committed context rollover list")
}

// joinRolloverBootstrap: command id and content of the bootstrap that seeded a
// rollover successor (was conversation_context_bootstraps).
func joinRolloverBootstrap(_ context.Context, _ seam.OpaqueID) (string, string, error) {
	return "", "", joinNeeds("a rollover successor's bootstrap")
}

// joinRolloverCommandFor: the rollover whose predecessor is this conversation.
func joinRolloverCommandFor(_ context.Context, _ seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinNeeds("the rollover that follows a conversation")
}

// joinRolloverOwnsParent: whether a rollover record owns this retained parent
// coordinate (closeout head, or the head its source operation produced).
func joinRolloverOwnsParent(_ context.Context, _ seam.ContextRollover, _ seam.ConversationCoordinate) (bool, error) {
	return false, joinNeeds("rollover ownership of a parent coordinate")
}

// joinRolloverForSourceOperation: the rollover started from this operation.
func joinRolloverForSourceOperation(_ context.Context, _ seam.OpaqueID) (command, phase, successorJSON string, found bool, err error) {
	return "", "", "", false, joinNeeds("the rollover started from an operation")
}

// joinChildOutcomeCandidates: retained outcome sources of a child origin after
// a cursor key (provider result, conversation result, decision, ...).
func joinChildOutcomeCandidates(_ context.Context, _ seam.OpaqueID, _ string, _ int) ([]seam.ChildOutcomeSource, error) {
	return nil, joinNeeds("a child's retained outcome sources")
}

// joinReadReceipt: the operation receipt a result names (was receipts).
func joinReadReceipt(_ context.Context, _, _ seam.OpaqueID) (seam.Receipt, error) {
	return seam.Receipt{}, joinNeeds("an operation's terminal receipt")
}

// dispatchIntentView is what the orphan and worker files read of a dispatch.
type dispatchIntentView struct {
	ConversationID     string
	ExpectedHeadID     string
	ExpectedGeneration int
	State              string
	Active             bool
	OriginJSON         string
	AcceptedJSON       string
	CommandJSON        string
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

// joinOperationStreamFrames: the retained stream-event payloads of an operation.
func joinOperationStreamFrames(_ context.Context, _ seam.OpaqueID) ([][]byte, error) {
	return nil, joinNeeds("an operation's retained stream events")
}

// joinNativeAbandonForSource: the latest native abandon action reply for a source operation.
func joinNativeAbandonForSource(_ context.Context, _ seam.OpaqueID) (raw, receiptID string, found bool, err error) {
	return "", "", false, joinNeeds("the native abandon action of a source operation")
}
