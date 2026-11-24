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

// ChildResultLabelsSchema reads many results' labels in one request. A
// transcript with many worker-result cards names them all at once to avoid
// a separate bridge request for each card when the conversation opens.
const ChildResultLabelsSchema = "gormlin.conversation.child-result-labels.v1"

// ChildResultLabelsMax bounds one batch; a page asks again for the remainder.
const ChildResultLabelsMax = 64

// ChildResultLabelsRequest names the results to label. Like the single read it
// carries no actor, endpoint or child: the host authorizes each id itself.
type ChildResultLabelsRequest struct {
	ResultIDs []OpaqueID `json:"result_ids"`
}

// ChildResultLabelUnavailable is one id the host could not label. Other ids in
// the same reply are unaffected.
type ChildResultLabelUnavailable struct {
	ResultID OpaqueID `json:"result_id"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
}

// ChildResultLabelsReply answers every requested id exactly once, in Labels or
// in Unavailable.
type ChildResultLabelsReply struct {
	SchemaVersion string                        `json:"schema_version"`
	Labels        []ChildResultLabel            `json:"labels"`
	Unavailable   []ChildResultLabelUnavailable `json:"unavailable"`
}
