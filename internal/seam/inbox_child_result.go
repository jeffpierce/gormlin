package seam

import "context"

// InboxChildResultKind declares what an inbox item's ChildResult describes.
type InboxChildResultKind string

// InboxChildResultV1 is the only declared kind: a published child result whose
// Content is a ChildResultInput in the ChildResultDeliveryShape.
const InboxChildResultV1 InboxChildResultKind = "child_result.v1"

// InboxChildResult declares that an inbox item carries a published child
// result. It is the only stored fact: everything a surface shows is derived
// on demand, from the item's own Content (decoded as the declared kind) and
// from the result's origin record (ChildResultLabel). It is never model input.
// The host sets it only when it publishes the result and drops it when the
// operator edits the item, so it always names the content that was sent.
type InboxChildResult struct {
	Kind     InboxChildResultKind `json:"kind"`
	ResultID OpaqueID             `json:"result_id"`
}

// ChildResultLabelSchema reads the operator-facing names of a child result.
const ChildResultLabelSchema = "gormlin.conversation.child-result-label.v1"

// ChildResultLabel names the child a result came from, derived on each read
// from the child's origin record: its conversation title, and its standing
// agent's display name (or the agent id when it has none).
type ChildResultLabel struct {
	SchemaVersion string   `json:"schema_version"`
	ResultID      OpaqueID `json:"result_id"`
	Title         string   `json:"title,omitempty"`
	Agent         string   `json:"agent"`
}

type ChildResultLabelReader interface {
	ReadChildResultLabel(context.Context, ChildResultObservationRequest) (ChildResultLabel, error)
}
