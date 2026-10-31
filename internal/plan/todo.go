package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// ValidateTodo checks a whole replacement list against the bounds.
func ValidateTodo(items []TodoItem) error {
	if len(items) > MaxTodoItems {
		return fmt.Errorf("a todo list holds at most %d items; this one has %d", MaxTodoItems, len(items))
	}
	for i, item := range items {
		if item.Text == "" {
			return fmt.Errorf("todo item %d has no text", i+1)
		}
		if n := utf8.RuneCountInString(item.Text); n > MaxTodoItemChars {
			return fmt.Errorf("todo item %d is %d characters; the limit is %d", i+1, n, MaxTodoItemChars)
		}
		switch item.Status {
		case StatusPending, StatusInProgress, StatusDone:
		default:
			return fmt.Errorf("todo item %d has status %q; use pending, in_progress or done", i+1, item.Status)
		}
	}
	return nil
}

// SetTodo replaces the conversation's whole todo list.
func (s *Service) SetTodo(ctx context.Context, conversationID, source string, items []TodoItem) error {
	if err := ValidateTodo(items); err != nil {
		return err
	}
	if items == nil {
		items = []TodoItem{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.facts.Append(ctx, conversationID, "todo", todoLine{Items: items, At: now()}); err != nil {
		return err
	}
	done := 0
	for _, item := range items {
		if item.Status == StatusDone {
			done++
		}
	}
	s.log.Info("todo replaced", "conversation_id", conversationID, "source", source, "items", len(items), "done", done)
	return nil
}

func (s *Service) todo(ctx context.Context, conversationID string) ([]TodoItem, string, error) {
	lines, _, err := s.facts.Read(ctx, conversationID, "todo", 1)
	if err != nil {
		return nil, "", fmt.Errorf("read todo for %s: %w", conversationID, err)
	}
	if len(lines) == 0 {
		return []TodoItem{}, "", nil
	}
	var line todoLine
	if err := json.Unmarshal(lines[0], &line); err != nil {
		return nil, "", fmt.Errorf("decode todo for %s: %w", conversationID, err)
	}
	if line.Items == nil {
		line.Items = []TodoItem{}
	}
	return line.Items, line.At, nil
}
