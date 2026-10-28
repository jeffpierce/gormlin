package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Join stubs owned by the catalog join agent.

// listConversationFacts lists every conversation transcript's facts.
func listConversationFacts(context.Context) ([]conversationFacts, error) {
	return nil, joinNeed("listing conversation transcripts with their facts", "conv-transcript")
}

// readConversationFacts reads one conversation's facts.
func readConversationFacts(context.Context, seam.OpaqueID) (conversationFacts, error) {
	return conversationFacts{}, joinNeed("one conversation's title and lineage facts", "conv-transcript")
}

// setConversationLineage appends the lineage fact line (root, parent, branch head).
func setConversationLineage(_ context.Context, id, root, parent, branchHead seam.OpaqueID) error {
	return joinNeed("appending lineage facts to conversation "+string(id), "conv-transcript")
}

// repointPendingInbox moves still-pending inbox items to the successor.
func repointPendingInbox(_ context.Context, from, to seam.OpaqueID) error {
	return joinNeed("repointing pending inbox items "+string(from)+" -> "+string(to), "conv-inbox")
}

// headAtGeneration names the head committed at a past generation.
func headAtGeneration(_ context.Context, conversation seam.OpaqueID, generation int) (seam.OpaqueID, error) {
	return "", joinNeed("the head of conversation "+string(conversation)+" at a past generation", "conv-transcript")
}

// appendConversationFact appends one fact line (name plus JSON body) to the
// conversation's transcript. The last line of a name wins on read.
func appendConversationFact(_ context.Context, conversationID, name string, _ any) error {
	return joinNeed(fmt.Sprintf("transcript fact line %q for %s", name, conversationID), "transcript leaf")
}

// lastConversationFact decodes the last fact line of a name into v.
func lastConversationFact(_ context.Context, conversationID, name string, _ any) (bool, error) {
	return false, joinNeed(fmt.Sprintf("transcript fact line %q for %s", name, conversationID), "transcript leaf")
}

// activeConfigRevision is the configuration revision the running product holds.
func activeConfigRevision(context.Context) (uint64, error) {
	return 0, joinNeed("active configuration revision", "config owner")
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

// conversationPrincipalID: the single principal of this installation.
func conversationPrincipalID(_ context.Context) (seam.OpaqueID, error) {
	return "", errors.New("join need: the catalog owner must provide the conversation principal id")
}

// newestCheckpointGeneration: context-checkpoint owner provides the newest
// covered generation at or before through for a conversation.
func newestCheckpointGeneration(_ context.Context, _ seam.OpaqueID, _ int) (int, error) {
	return 0, nil
}

// savedBranchChoice: model-choice owner provides the saved route choice of a
// conversation, nil when none.
func savedBranchChoice(_ context.Context, conversationID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	return nil, errors.New("join need: model-choice owner must provide the saved choice of conversation " + string(conversationID))
}

// joinPrincipalID is the single conversation principal.
func joinPrincipalID(_ context.Context) (seam.OpaqueID, error) {
	return "", joinMissing("the in-process conversation principal id")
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
