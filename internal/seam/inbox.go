package seam

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// InboxContent is the model input of one delivered batch. A batch carrying
// two or more child results opens with their digest (inbox_digest.go).
func InboxContent(items []InboxItem) Content {
	var content Content
	var imageFailures []string
	imageFailuresAdded := false
	addImageFailures := func() {
		if imageFailuresAdded || len(imageFailures) == 0 {
			return
		}
		imageFailuresAdded = true
		var note strings.Builder
		note.WriteString("Host: the operator did not see these images:\n")
		for i, line := range imageFailures {
			if i == 10 {
				fmt.Fprintf(&note, "and %d more image failures\n", len(imageFailures)-10)
				break
			}
			note.WriteString(line)
			note.WriteByte('\n')
		}
		content.Blocks = append(content.Blocks, ContentBlock{Type: ContentBlockText, Text: note.String(), HostPromptMetadata: true})
	}
	if digest, ok := ChildResultDigest(items); ok {
		content.Blocks = append(content.Blocks, digest)
	}
	for _, item := range items {
		if item.IsHostImageNote() {
			imageFailures = append(imageFailures, strings.TrimPrefix(item.Content.Blocks[0].Text, "Host: "))
			continue
		}
		addImageFailures()
		if message := item.AgentMessage; message != nil {
			label := fmt.Sprintf("Message from %s (%s), another standing agent. Urgency: %s. Sent: %s. Inbox item: %s.",
				message.SenderName, message.SenderID, message.Urgency, item.CreatedAt.UTC().Format(time.RFC3339Nano), item.ItemID)
			if item.EditedBy != "" {
				label += " Edited by the operator."
			}
			content.Blocks = append(content.Blocks, ContentBlock{Type: ContentBlockText, Text: label + "\n"})
		} else if item.Origin != "operator" || item.SourceRef != "" {
			label := fmt.Sprintf("Message from %s (inbox item %s)", item.SourceRef, item.ItemID)
			if item.EditedBy != "" {
				label += "; edited by the operator"
			}
			content.Blocks = append(content.Blocks, ContentBlock{Type: ContentBlockText, Text: label + ":\n"})
		}

		content.Blocks = append(content.Blocks, item.Content.Blocks...)
	}
	addImageFailures()
	return content
}

// InboxOrigin says who put an inbox item in the queue.
type InboxOrigin string

const (
	InboxOriginOperator InboxOrigin = "operator"
	InboxOriginAgent    InboxOrigin = "agent"
	InboxOriginJob      InboxOrigin = "job"
	InboxOriginGoal     InboxOrigin = "goal"
	InboxOriginWake     InboxOrigin = "wake"
	InboxOriginDAGHold  InboxOrigin = "dag_hold"
)

// InboxSourceReviewFeedback is the source of review feedback the host queues
// for the work that proposed a change. It keeps the operator origin (the
// review replay contract reads it), but it is woken work, not the person
// typing into that conversation.
const InboxSourceReviewFeedback = "review feedback"

// IsDirectOperatorInput reports whether the person typed this item into the
// conversation themselves. The operator origin alone does not say so: review
// feedback is queued by the host with that origin.
func (item InboxItem) IsDirectOperatorInput() bool {
	return item.Origin == InboxOriginOperator && item.SourceRef != InboxSourceReviewFeedback
}

// InboxScope says which pending items one delivery takes from a conversation.
type InboxScope string

const (
	// InboxScopeAll takes every pending item, as a delivery always has.
	InboxScopeAll InboxScope = ""
	// InboxScopeDirectOperator takes only what the person typed there: the
	// conversation's woken work waits (a goal holds it).
	InboxScopeDirectOperator InboxScope = "direct_operator"
)

// Takes reports whether a delivery in this scope takes the item.
func (s InboxScope) Takes(item InboxItem) bool {
	return s != InboxScopeDirectOperator || item.IsDirectOperatorInput()
}

// InScope keeps the items a delivery in this scope takes, in order.
func (s InboxScope) InScope(items []InboxItem) []InboxItem {
	if s == InboxScopeAll {
		return items
	}
	out := make([]InboxItem, 0, len(items))
	for _, item := range items {
		if s.Takes(item) {
			out = append(out, item)
		}
	}
	return out
}

// InboxState is where an inbox item is in its delivery.
type InboxState string

const (
	InboxStatePending   InboxState = "pending"
	InboxStatePreparing InboxState = "preparing"
	InboxStateDelivered InboxState = "delivered"
	InboxStateFailed    InboxState = "failed"
	InboxStateRemoved   InboxState = "removed"
	InboxStateCancelled InboxState = "cancelled"
)

// InboxBoundary is the model-turn boundary an item is prepared to cross.
type InboxBoundary string

const (
	InboxBoundaryToolRound InboxBoundary = "tool_round"
)

// Inbox messages belong to a conversation, never an observed operation generation.
// Boot re-offers durable pending items only when the transcript proves they are unclaimed.
// Preparing is an immutable reservation, not evidence of model receipt.
type InboxItem struct {
	Provenance           *TranscriptProvenance `json:"provenance,omitempty"`
	ItemID               OpaqueID              `json:"item_id"`
	InterruptOperationID OpaqueID              `json:"interrupt_operation_id,omitempty"`
	ConversationID       OpaqueID              `json:"conversation_id"`
	Origin               InboxOrigin           `json:"origin"`
	Transport            string                `json:"transport,omitempty"`
	EditedBy             OpaqueID              `json:"edited_by,omitempty"`
	SourceRef            string                `json:"source_ref,omitempty"`
	DAGHold              *InboxDAGHold         `json:"dag_hold,omitempty"`
	AgentMessage         *InboxAgentMessage    `json:"agent_message,omitempty"`
	ChildResult          *InboxChildResult     `json:"child_result,omitempty"`
	Content              Content               `json:"content"`
	State                InboxState            `json:"state"`
	Revision             int64                 `json:"revision"`
	ArrivalSequence      int64                 `json:"arrival_sequence"`
	CreatedAt            time.Time             `json:"created_at"`
	OperationID          OpaqueID              `json:"operation_id,omitempty"`
	Boundary             InboxBoundary         `json:"boundary,omitempty"`
	Sequence             uint64                `json:"sequence,omitempty"`
	Cause                string                `json:"cause,omitempty"`
	Send                 *SendCommand          `json:"-"`
}

// IsHostImageNote recognizes the host-only inbox representation. SourceRef is
// assigned by host code and is not accepted from the inbox wire request.
func (item InboxItem) IsHostImageNote() bool {
	return item.Origin == InboxOriginWake && item.SourceRef == "Host" && len(item.Content.Blocks) == 1 &&
		item.Content.Blocks[0].Type == ContentBlockText && strings.HasPrefix(item.Content.Blocks[0].Text, "Host: the operator did not see image ")
}

// InboxDelivery associates a source item with its actual shared model operation.
// Several source items can truthfully name the same acceptance and result.
type InboxDelivery struct {
	Item     InboxItem `json:"item"`
	Accepted *Accepted `json:"accepted,omitempty"`
	Result   *Result   `json:"result,omitempty"`
}

type InboxActivationStore interface {
	ListPendingInboxOwners(context.Context, SurfaceEndpoint) ([]AttachmentCoordinate, error)
	AdoptLegacyInbox(context.Context, SurfaceEndpoint) error
}

type InboxSubmit struct {
	InterruptOperationID OpaqueID           `json:"-"`
	FallbackBinding      *BindingCoordinate `json:"-"`
	FallbackRouteModel   *RouteModelIntent  `json:"-"`
	// ExactTarget is set by page ingress after resolving its open attachment.
	ExactTarget bool `json:"-"`
	// HostAuthored is set only by host code, never by the inbox wire request.
	HostAuthored bool `json:"-"`
	// HostSourceRef is a host-owned retained source label for ordinary inbox items.
	HostSourceRef string `json:"-"`
	AttachmentCoordinate
	ItemID     OpaqueID          `json:"item_id"`
	Content    Content           `json:"content"`
	Mode       string            `json:"mode"`
	RouteModel *RouteModelIntent `json:"route_model,omitempty"`
	// OnQueued is called once the item is held in memory and before it is saved to
	// the transcript. Send now uses it to cancel the running turn before any disk
	// write, so a slow or failing write cannot keep the turn running.
	OnQueued func() `json:"-"`
}

type InboxControlSubmission struct {
	Interrupt bool
	Item      InboxItem
	Command   LiveControlCommand
	Owner     AttachmentCoordinate
}
type InboxControlStore interface {
	SubmitInboxControl(context.Context, LiveControlBegin) (InboxControlSubmission, error)
}

type InboxMutation struct {
	AttachmentCoordinate
	ItemID           OpaqueID `json:"item_id"`
	ExpectedRevision int64    `json:"expected_revision"`
	Content          Content  `json:"content"`
}

type InboxBatch struct {
	Items    []InboxItem
	Turn     *WorkingTurn
	Revision uint64
}

type InboxStore interface {
	SubmitInbox(context.Context, InboxSubmit) (InboxItem, error)
	ListInbox(context.Context, AttachmentCoordinate) ([]InboxItem, error)
	EditInbox(context.Context, InboxMutation, bool) (InboxItem, error)
	PrepareInboxTurn(context.Context, LiveControlTarget, uint64) (InboxBatch, error)
	PrepareInboxStart(context.Context, OpaqueID) ([]InboxItem, error)
	FinishInbox(context.Context, []OpaqueID, OpaqueID, InboxState, string) error
	BindInboxAttempt(context.Context, []OpaqueID, OpaqueID, OpaqueID) error
	RecoverInbox(context.Context, OpaqueID, []OpaqueID) error
}

// InboxScopedTurnStore prepares a tool round's inbox batch from only the
// items a scope takes; PrepareInboxTurn is the same with InboxScopeAll.
type InboxScopedTurnStore interface {
	PrepareInboxTurnScoped(context.Context, LiveControlTarget, uint64, InboxScope) (InboxBatch, error)
}

// InboxInterruptStore durably binds a Send-now interrupt to the exact batch
// already pending when the host captures its active operation target.
type InboxInterruptStore interface {
	CapturePendingInboxInterrupt(context.Context, AttachmentCoordinate, OpaqueID) (InboxInterruptCapture, error)
}

type InboxStopIntent string

const (
	InboxStopIntentStop      InboxStopIntent = "stop"
	InboxStopIntentInterrupt InboxStopIntent = "interrupt"
)

type InboxInterruptCapture struct {
	PendingItemIDs     []OpaqueID `json:"pending_item_ids"`
	MatchedItemIDs     []OpaqueID `json:"matched_item_ids"`
	SkippedPriorIntent int        `json:"skipped_prior_intent"`
}

// Conversation notices are presentation evidence, never model input. Repeated
// occurrences share a condition row while retaining their individual identity.
type ConversationNoticeOccurrence struct {
	EventID    OpaqueID  `json:"event_id"`
	ObservedAt time.Time `json:"observed_at"`
}
type ConversationNotice struct {
	NoticeID          OpaqueID                       `json:"notice_id"`
	ConversationID    OpaqueID                       `json:"conversation_id"`
	Code              string                         `json:"code"`
	Message           string                         `json:"message"`
	AnchorOperationID OpaqueID                       `json:"anchor_operation_id,omitempty"`
	Generation        int64                          `json:"generation"`
	Sequence          float64                        `json:"sequence"`
	Historical        bool                           `json:"historical"`
	Occurrences       []ConversationNoticeOccurrence `json:"occurrences"`
}
type ConversationNoticeStore interface {
	RecordConversationNotice(context.Context, AttachmentCoordinate, ConversationNotice, OpaqueID) (ConversationNotice, error)
	ListConversationNotices(context.Context, AttachmentCoordinate) ([]ConversationNotice, error)
}

// InboxChangedSchema is the frame schema recorded when an inbox item settles
// inside the operation that owns it.
const InboxChangedSchema = "gormlin.conversation.inbox.changed.v1"

// InboxChangedEvent is the body of that frame.
type InboxChangedEvent struct {
	Item InboxItem `json:"item"`
}

type inboxDeliveryDiagnosticOwnerKey struct{}

// WithInboxDeliveryDiagnosticOwner identifies a caller that will report any
// FinishInbox error itself. The store returns the full cause without raising
// a second operator alert for the same write.
func WithInboxDeliveryDiagnosticOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, inboxDeliveryDiagnosticOwnerKey{}, true)
}

func HasInboxDeliveryDiagnosticOwner(ctx context.Context) bool {
	owned, _ := ctx.Value(inboxDeliveryDiagnosticOwnerKey{}).(bool)
	return owned
}
