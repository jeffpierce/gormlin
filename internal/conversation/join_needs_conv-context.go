package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stubs for state that another wave B leaf owns. Each fails at the point of
// cause with the owner named; the join replaces the body with a call into the
// owner's file-backed code. Nothing here is a fallback.

func joinNeed(what, owner string) error {
	return fmt.Errorf("conversation: join needs %s from %s (not yet wired)", what, owner)
}

// conversationFacts is one conversation as its transcript file states it:
// owner, head, and the last-wins fact lines (title, lineage).
type conversationFacts struct {
	ConversationID, StandingAgentID seam.OpaqueID
	HeadID                          seam.OpaqueID
	Generation                      int
	CreatedAt                       time.Time
	Title, TitleSource              string
	MetadataRevision                int64
	Root                            seam.OpaqueID
	Parent, BranchHead              *seam.OpaqueID
}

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

// dispatchFacts is the in-process view of one accepted operation.
type dispatchFacts struct {
	Found, Active      bool
	State              string
	ConversationID     seam.OpaqueID
	ExpectedHeadID     seam.OpaqueID
	ExpectedGeneration int
	Command            *seam.SendCommand
}

func readDispatchFacts(_ context.Context, op seam.OpaqueID) (dispatchFacts, error) {
	return dispatchFacts{}, joinNeed("dispatch facts of operation "+string(op), "conv-native")
}

// activeDispatchFor names the operation currently running in a conversation.
func activeDispatchFor(_ context.Context, conversation seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return "", false, joinNeed("the running operation of conversation "+string(conversation), "conv-native")
}

// conversationActivityCounts counts dispatches, operations and unsettled work.
func conversationActivityCounts(_ context.Context, conversation seam.OpaqueID) (dispatches, operations, unsettled int, err error) {
	return 0, 0, 0, joinNeed("operation counts of conversation "+string(conversation), "conv-native")
}

// repointPendingInbox moves still-pending inbox items to the successor.
func repointPendingInbox(_ context.Context, from, to seam.OpaqueID) error {
	return joinNeed("repointing pending inbox items "+string(from)+" -> "+string(to), "conv-inbox")
}

// attachmentByID reads one attachment (in-process endpoints/attachments).
func attachmentByID(_ context.Context, id seam.OpaqueID) (seam.ConversationAttachment, error) {
	return seam.ConversationAttachment{}, joinNeed("attachment "+string(id), "conv-native")
}

// closeAttachment closes the attachment at the given revision and returns it.
func closeAttachment(_ context.Context, id seam.OpaqueID, revision int64) (seam.ConversationAttachment, error) {
	return seam.ConversationAttachment{}, joinNeed("closing attachment "+string(id), "conv-native")
}

// settleInactiveWorkOperation settles a work-origin operation the host no
// longer runs as interrupted.
func settleInactiveWorkOperation(_ context.Context, s *Store, op string) error {
	return joinNeed("settling interrupted work operation "+op, "conv-native")
}

// headAtGeneration names the head committed at a past generation.
func headAtGeneration(_ context.Context, conversation seam.OpaqueID, generation int) (seam.OpaqueID, error) {
	return "", joinNeed("the head of conversation "+string(conversation)+" at a past generation", "conv-transcript")
}
