package seam

import "context"

// SchemaConversationBranch copies committed history through a chosen exchange
// into a new conversation.
const SchemaConversationBranch = "gormlin.conversation.branch.v1"

// BranchConversationCommand creates a new conversation whose history is a
// copy of the source's committed pairs through ThroughGeneration
// (conversation-workflow.v1: Branch preserves source-head provenance and
// mints independent identities and provider contexts). The source is never
// changed. ThroughGeneration 0 branches before the first message.
//
// The shell uses it three ways: "Branch from here" on an answer (through that
// answer's generation), "Edit and resend" on a sent message (through the
// generation before it, with the old text placed in the new composer), and
// rewinding to a chosen point (the original stays intact beside the branch).
type BranchConversationCommand struct {
	CatalogActionOwner
	AttachmentID                   OpaqueID `json:"attachment_id"`
	ConversationID                 OpaqueID `json:"conversation_id"`
	ExpectedHeadID                 OpaqueID `json:"expected_head_id"`
	ExpectedConversationGeneration int      `json:"expected_conversation_generation"`
	ThroughGeneration              int      `json:"through_generation"`
	Title                          string   `json:"title,omitempty"`
	// OmittedParts counts the non-text parts (images, files) of the message an
	// Edit and resend starts from; the composer carries only its text. It is
	// recorded in the branch receipt so the new tab can say what was left out.
	OmittedParts int `json:"omitted_parts,omitempty"`
}

// BranchModelChoiceSource says where a branch's saved model choice came from.
type BranchModelChoiceSource string

const (
	BranchModelChoiceSaved        BranchModelChoiceSource = "saved"
	BranchModelChoiceLastAccepted BranchModelChoiceSource = "last_accepted"
	BranchModelChoiceNone         BranchModelChoiceSource = "none"
)

// ConversationBranchReceipt says what a branch carried over and what it did
// not, so the new tab can tell the operator before the first send.
type ConversationBranchReceipt struct {
	CopiedExchanges int   `json:"copied_exchanges"`
	CopiedBytes     int64 `json:"copied_bytes"`
	// ModelChoiceSource is "saved" (the source's saved choice was copied),
	// "last_accepted" (the source had none; the route-model of its newest
	// accepted turn became the branch's saved choice), or "none" (the branch
	// falls back to the agent preference or principal default).
	ModelChoiceSource BranchModelChoiceSource `json:"model_choice_source"`
	VendorModelID     string                  `json:"vendor_model_id,omitempty"`
	// SourceCheckpointGeneration is set when the source has a context
	// checkpoint at or before the branch point that the branch does not
	// inherit: the branch's first turn sends the whole copied history.
	SourceCheckpointGeneration int `json:"source_checkpoint_generation,omitempty"`
	OmittedParts               int `json:"omitted_parts,omitempty"`
}

// ConversationBranchStore admits Branch with the same host-stamped command
// identity, exact attachment and exact source head as Duplicate.
type ConversationBranchStore interface {
	BranchConversation(context.Context, BranchConversationCommand) (ConversationMutation, error)
}
