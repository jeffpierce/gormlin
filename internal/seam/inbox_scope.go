package seam

import "context"

// InboxSourceReviewFeedback is the source of review feedback the host queues
// for the work that proposed a change. It keeps the operator origin (the
// review replay contract reads it), but it is woken work, not the person
// typing into that conversation.
const InboxSourceReviewFeedback = "review feedback"

// IsDirectOperatorInput reports whether the person put this item in the
// conversation themselves: their own message, or their answer to a Jobs
// worker's dag_hold. The operator origin alone does not say so: review
// feedback is queued by the host with that origin.
func (item InboxItem) IsDirectOperatorInput() bool {
	if item.Origin == InboxOriginDAGHold {
		return true
	}
	return item.Origin == InboxOriginOperator && item.SourceRef != InboxSourceReviewFeedback
}

// InboxScope says which pending items one delivery takes from a conversation.
type InboxScope string

const (
	// InboxScopeAll takes every pending item, as a delivery always has.
	InboxScopeAll InboxScope = ""
	// InboxScopeDirectOperator takes only what the person put there (and the
	// host's image notes that travel with it): the conversation's woken work
	// waits, because the goal that started the conversation holds it.
	InboxScopeDirectOperator InboxScope = "direct_operator"
)

// Takes reports whether a delivery in this scope takes the item.
func (s InboxScope) Takes(item InboxItem) bool {
	return s != InboxScopeDirectOperator || item.IsDirectOperatorInput() || item.IsHostImageNote()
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

// OutsideTasks leaves out the steers sent to a Jobs task: they belong to a turn
// of the task, never to an ordinary one in its worker's conversation.
func OutsideTasks(items []InboxItem) []InboxItem {
	out := make([]InboxItem, 0, len(items))
	for _, item := range items {
		if item.TaskOriginID == "" {
			out = append(out, item)
		}
	}
	return out
}

// InboxScopedTurnStore prepares a tool round's inbox batch from only the
// items a scope takes; PrepareInboxTurn is the same with InboxScopeAll.
type InboxScopedTurnStore interface {
	PrepareInboxTurnScoped(context.Context, LiveControlTarget, uint64, InboxScope) (InboxBatch, error)
}
