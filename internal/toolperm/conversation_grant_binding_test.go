package toolperm_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestConversationApprovalTakesEffectWithinOriginAndCappedChild(t *testing.T) {
	for _, tc := range []struct{ name, role, ruleScope string }{
		{"ordinary-wildcard", "issuer", "*"},
		{"ordinary-directory", "issuer", "path:here"},
		{"capped-child", "child", "*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role, ruleScope := tc.role, tc.ruleScope
			if ruleScope == "path:here" {
				path, _ := filepath.Abs(".")
				ruleScope = "path:" + path
			}
			rules := []seam.PermissionRule{{Subject: "fs.read", Agent: "issuer", Scope: ruleScope, Level: seam.PermissionAsk},
				{Subject: "fs.read", Agent: "child", Scope: "*", Level: seam.PermissionAsk}}
			cfg := &fakeConfig{security: seam.SecurityConfig{Permissions: rules}, revision: 1}
			questions := askuser.New()
			authority, err := toolperm.New(toolperm.Deps{Security: cfg.read, Questions: questions, Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			registry := tools.NewRegistry(tools.AllowAllLocal{})
			registry.Register(tools.ToolDefinition{Name: "fs", Description: "x", InputSchema: []byte(`{"type":"object"}`)},
				func(ctx context.Context, call tools.ToolCall) (string, error) {
					return "ran", tools.CheckExecutionOperatorGrant(ctx)
				})
			registry.SetPermissions(authority, nil)
			snapshot, err := authority.CaptureOperatorGrant(context.Background(), seam.OperatorGrantSnapshot{
				PrincipalID: "local", StandingAgentID: "issuer", ConversationID: "issuer-chat",
				PermissionCeiling: seam.PermissionTierPlan, PermissionTier: seam.ResolvedPermissionTier{
					Tier: seam.PermissionTierPlan, ConfigRevision: seam.ConfigRevisionInt(1),
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			cid := seam.OpaqueID(role + "-chat")
			type beforeHandlerHook struct{}
			run := func(ctx context.Context, call, target string, actor seam.OpaqueID, op string, g *seam.OperatorGrantSnapshot) tools.ToolResult {
				ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: seam.OpaqueID(op), StandingAgentID: actor,
					AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: cid}},
					OperatorGrant:  g, CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
					EnterTool: func(entered context.Context, _ string, waiting bool) (func(context.Context) error, error) {
						if hook, _ := entered.Value(beforeHandlerHook{}).(func()); !waiting && hook != nil {
							hook()
						}
						return func(context.Context) error { return nil }, nil
					},
				})
				result, err := registry.Run(ctx, tools.ToolCall{ID: call, Name: "fs", Arguments: []byte(`{"action":"read","path":"` + target + `"}`)})
				if err != nil {
					t.Error(err)
				}
				return result
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			first := make(chan tools.ToolResult, 1)
			go func() { first <- run(ctx, "first", "one", seam.OpaqueID(role), "op", snapshot) }()
			q := exactPending(t, questions)
			if _, err := questions.Answer(askuser.Answer{QuestionID: q.ID, CommandID: "yes", Outcome: askuser.OutcomeSelected, Selected: []int{1}}); err != nil {
				t.Fatal(err)
			}
			if result := <-first; result.IsError || result.Content != "ran" {
				t.Fatalf("first action: %+v", result)
			}
			repeatCtx, cancelRepeat := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancelRepeat()
			if result := run(repeatCtx, "second", "one", seam.OpaqueID(role), "op-next", snapshot); result.IsError || result.Content != "ran" {
				t.Fatalf("the same conversation's approved action asked again: %+v", result)
			}
			// Ordinary approval covers the rule's scope, but handing work off
			// never turns that scope into permission for the next helper target.
			checkNew, stopNew := context.WithTimeout(ctx, 200*time.Millisecond)
			result := run(checkNew, "other-path", "two", seam.OpaqueID(role), "other-op", snapshot)
			stopNew()
			if role == "issuer" && tc.ruleScope == "*" && (result.IsError || result.Content != "ran") {
				t.Fatalf("ordinary conversation asked again within the approved rule scope: %+v", result)
			}
			if (role == "child" || tc.ruleScope != "*") && !result.IsError {
				t.Fatal("a helper or explicitly scoped ordinary approval was reused for a different path")
			}
			checkChild, stopChild := context.WithTimeout(ctx, 30*time.Millisecond)
			result = run(checkChild, "grandchild", "one", "grandchild", "other-op", snapshot)
			stopChild()
			if !result.IsError {
				t.Fatal("a grandchild reused the approval")
			}
			unrelated := snapshot.Clone()
			unrelated.ConversationID = "different-issuer"
			other, cancelOther := context.WithTimeout(ctx, 30*time.Millisecond)
			if result := run(other, "other-issuer", "one", seam.OpaqueID(role), "another-op", unrelated); !result.IsError {
				t.Fatal("another issuer reused the approval")
			}
			cancelOther()
			if grants := authority.Grants(); len(grants) != 1 {
				t.Fatal("expected one grant")
			}
			hook := context.WithValue(ctx, beforeHandlerHook{}, func() {
				if err := authority.Revoke(authority.Grants()[0].ID); err != nil {
					t.Error(err)
				}
			})
			if result := run(hook, "revoked-during-admit", "one", seam.OpaqueID(role), "op-next", snapshot); !result.IsError {
				t.Fatal("effect accepted the grant revoked after admission")
			}
			if result := run(ctx, "first", "one", seam.OpaqueID(role), "op", snapshot); !result.IsError ||
				!strings.Contains(result.Content, "approval was already used") {
				t.Fatalf("retry recreated a revoked grant from a settled answer: %+v", result)
			}
			if len(authority.Grants()) != 0 {
				t.Fatal("a replay installed a fresh grant")
			}
			check, stop := context.WithTimeout(ctx, 30*time.Millisecond)
			defer stop()
			if result := run(check, "revoked", "one", seam.OpaqueID(role), "op-next", snapshot); !result.IsError {
				t.Fatal("revoked approval still works")
			}
			pending := make(chan tools.ToolResult, 1)
			go func() { pending <- run(ctx, "new-policy", "one", seam.OpaqueID(role), "op-next", snapshot) }()
			q = exactPending(t, questions)
			path, _ := filepath.Abs("one")
			cfg.mu.Lock()
			cfg.security.Permissions = append(cfg.security.Permissions, seam.PermissionRule{Subject: "fs.read", Agent: role,
				Scope: "path:" + path, Level: seam.PermissionAsk})
			cfg.revision++
			cfg.mu.Unlock()
			if _, err := questions.Answer(askuser.Answer{QuestionID: q.ID, CommandID: "yes-stale", Outcome: askuser.OutcomeSelected, Selected: []int{1}}); err != nil {
				t.Fatal(err)
			}
			if result := <-pending; !result.IsError || !strings.Contains(result.Content, "permissions changed") {
				t.Fatalf("an approval opened under a different live policy admitted the effect: %+v", result)
			}
			if len(authority.Grants()) != 0 {
				t.Fatal("a stale prompt left behind an effective grant")
			}
		})
	}
}
