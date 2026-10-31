package codex

import "context"

// TodoItem is one step of Codex's own plan, in the host todo list's terms:
// status is pending, in_progress or done.
type TodoItem struct {
	Text   string
	Status string
}

// todoObserver receives each plan update Codex reports for a conversation.
// The host sets it once while it composes; the conversation todo list is the
// one place those updates are shown.
var todoObserver func(ctx context.Context, conversationID string, items []TodoItem) error

// SetTodoObserver installs the receiver of Codex plan updates.
func SetTodoObserver(observer func(ctx context.Context, conversationID string, items []TodoItem) error) {
	todoObserver = observer
}
