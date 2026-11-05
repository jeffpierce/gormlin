package seam

// InboxChildResultKind declares what an inbox item's ChildResult describes.
type InboxChildResultKind string

// InboxChildResultV1 is the only declared kind: a published child result.
const InboxChildResultV1 InboxChildResultKind = "child_result.v1"

// InboxChildResult is the operator's view of an inbox item that carries a
// published child result. A surface draws the item from these declared fields
// and never decodes the item's Content to learn what it is. It is never model
// input: the item's Content, unchanged, is what the parent model receives.
// The host sets it only when it publishes the result and drops it when the
// operator edits the item, so it always describes the content that was sent.
type InboxChildResult struct {
	Kind     InboxChildResultKind `json:"kind"`
	ResultID OpaqueID             `json:"result_id"`
	// Title is the child conversation's title; Agent names the child's
	// standing agent (its display name, or its id when it has none).
	Title   string  `json:"title,omitempty"`
	Agent   string  `json:"agent"`
	Outcome Outcome `json:"outcome"`
	// FinalText is the child's final text exactly as delivered to the parent.
	// FinalTextNote is the host's account of a missing, partial or truncated
	// final text.
	FinalText     string `json:"final_text,omitempty"`
	FinalTextNote string `json:"final_text_note,omitempty"`
	ToolCalls     int    `json:"tool_calls"`
}
