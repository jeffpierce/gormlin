package toolperm_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Both subjects ask, on one card. The handler has already entered the host
// call when it learns the target, so it must park, not enter a second time.
func TestLocalReadCard(t *testing.T) {
	for _, label := range []string{"Allow once", "Deny", "Allow for this conversation", "Always allow"} {
		t.Run(label, func(t *testing.T) {
			m := newMoves(t)
			m.rule("fs", m.here, seam.PermissionAsk)
			m.rule("browser", m.here, seam.PermissionAsk)
			m.capture(m.agent, m.chat)
			m.registry.Register(tools.ToolDefinition{Name: "browser"}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
				return "", tools.AdmitLocalReads(ctx, m.a("x"))
			})
			parked := 0
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "op-1", StandingAgentID: m.agent,
				AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: m.chat}},
				OperatorGrant:  m.grant, CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
				EnterTool: func(_ context.Context, _ string, wait bool) (func(context.Context) error, error) {
					if wait {
						t.Error("entered twice")
					}
					return func(context.Context) error { return nil }, nil
				},
				ParkForOperator: func(context.Context, string) (func(context.Context) error, error) {
					parked++
					return func(context.Context) error { return nil }, nil
				},
			})
			run := func() tools.ToolResult {
				result, err := m.registry.Run(ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Name: "browser", Arguments: []byte(`{"action":"new_tab"}`)})
				if err != nil {
					t.Error(err)
				}
				return result
			}
			done := make(chan tools.ToolResult, 1)
			go func() { done <- run() }()
			card := exactPending(t, m.questions)
			if !strings.Contains(card.Question, m.a("x")) || !strings.Contains(card.Question, "browser.new_tab") {
				t.Error(card.Question)
			}
			m.answer(t, label)
			if result := <-done; result.IsError != (label == "Deny") || parked != 1 {
				t.Fatalf("%s: parked=%d result=%s", label, parked, result.Content)
			}
			if label == "Always allow" {
				rules, _ := m.cfg.read()
				if len(rules.Permissions) != 4 {
					t.Fatalf("saved %+v", rules.Permissions)
				}
				// A fresh call uses the newly saved configuration, not the frozen Ask.
				m.capture(m.agent, m.chat)
				e := tools.ExecutionContextFrom(ctx)
				e.OperatorGrant = m.grant
				ctx = tools.WithExecutionContext(ctx, e)
			}
			if label == "Always allow" || label == "Allow for this conversation" {
				if result := run(); result.IsError || parked != 1 {
					t.Fatalf("asked again: %s", result.Content)
				}
			}
		})
	}
}
