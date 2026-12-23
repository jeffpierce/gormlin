package toolperm_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// fakeConfig is a one-section config authority: ReadConfig and ApplyConfig move
// the security section the way the real authority does.
type fakeConfig struct {
	mu       sync.Mutex
	security seam.SecurityConfig
	revision uint64
	saving   func() // runs once, as a save reaches the settings
}

func (f *fakeConfig) ReadConfig(context.Context) (seam.ConfigView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return seam.ConfigView{Revision: f.revision, Security: f.security}, nil
}

func (f *fakeConfig) ApplyConfig(_ context.Context, cmd seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	if saving := f.saving; saving != nil {
		f.saving = nil
		saving()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	next, err := config.ApplyAlwaysAllow(f.security, *cmd.Patch.AlwaysAllow)
	if err != nil {
		return seam.ConfigApplyReceipt{Outcome: "rejected", ErrorCode: seam.CodeConfigConflict, Message: err.Error()}, nil
	}
	f.security = next
	f.revision++
	rev := f.revision
	return seam.ConfigApplyReceipt{Outcome: "applied", ResultingRevision: &rev}, nil
}

func (f *fakeConfig) read() (seam.SecurityConfig, uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.security, f.revision
}

type harness struct {
	cfg       *fakeConfig
	questions *askuser.Service
	registry  *tools.Registry
	runs      int
}

func newHarness(t *testing.T, rules ...seam.PermissionRule) *harness {
	t.Helper()
	h := &harness{cfg: &fakeConfig{security: seam.SecurityConfig{Permissions: rules}, revision: 1}, questions: askuser.New(), registry: tools.NewRegistry(tools.AllowAllLocal{})}
	perms, err := toolperm.New(toolperm.Deps{Security: h.cfg.read, Questions: h.questions, Config: h.cfg})
	if err != nil {
		t.Fatal(err)
	}
	h.registry.Register(tools.ToolDefinition{Name: "exec", Description: "x", InputSchema: []byte(`{"type":"object"}`)},
		func(context.Context, tools.ToolCall) (string, error) { h.runs++; return "ran", nil })
	h.registry.SetPermissions(perms, func(string, string) toolperm.Risk { return toolperm.RiskUnreviewed })
	return h
}

func (h *harness) run(t *testing.T, id string) tools.ToolResult {
	t.Helper()
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1", StandingAgentID: "agent-a",
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conv-1"}},
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		}})
	result, err := h.registry.Run(ctx, tools.ToolCall{ID: id, Name: "exec", Arguments: []byte(`{"command":"echo hi"}`)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// answer picks card option label on the next pending question.
func (h *harness) answer(t *testing.T, label string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, q := range h.questions.Pending() {
			for i, o := range q.Options {
				if o.Label == label {
					if _, err := h.questions.Answer(askuser.Answer{QuestionID: q.ID, CommandID: seam.NewOpaqueID(), Outcome: askuser.OutcomeSelected, Selected: []int{i}}); err != nil {
						t.Error(err)
					}
					return
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("no card offering %q appeared", label)
}

func TestDefaultAllowsAndDenyRuleRefuses(t *testing.T) {
	h := newHarness(t)
	if r := h.run(t, "c1"); r.IsError || h.runs != 1 {
		t.Fatalf("default should allow: %+v", r)
	}
	h = newHarness(t, seam.PermissionRule{Subject: "exec", Agent: "*", Scope: "*", Level: seam.PermissionDeny})
	r := h.run(t, "c1")
	if !r.IsError || !strings.Contains(r.Content, tools.CodeToolPermissionDenied) || h.runs != 0 {
		t.Fatalf("deny rule should refuse: %+v", r)
	}
}

func TestAskCardChoicesAreRemembered(t *testing.T) {
	ask := seam.PermissionRule{Subject: "exec.run", Agent: "*", Scope: "*", Level: seam.PermissionAsk}
	h := newHarness(t, ask)
	go h.answer(t, "Allow for this conversation")
	if r := h.run(t, "c1"); r.IsError {
		t.Fatalf("allowed once: %+v", r)
	}
	if got := len(h.questions.Pending()); got != 0 {
		t.Fatalf("pending after answer: %d", got)
	}
	if r := h.run(t, "c2"); r.IsError { // covered by the grant: no card, so no answer goroutine
		t.Fatalf("grant should cover the second call: %+v", r)
	}

	h = newHarness(t, ask)
	go h.answer(t, "Always allow")
	if r := h.run(t, "c1"); r.IsError {
		t.Fatalf("always: %+v", r)
	}
	rules, rev := h.cfg.read()
	if rev != 2 || len(rules.Permissions) != 2 || rules.Permissions[1].Level != seam.PermissionAlwaysAllow || rules.Permissions[1].Agent != "agent-a" {
		t.Fatalf("always allow should be stored as a more specific rule: rev=%d %+v", rev, rules.Permissions)
	}
	if r := h.run(t, "c2"); r.IsError {
		t.Fatalf("stored rule should win over the ask rule: %+v", r)
	}

	h = newHarness(t, ask)
	go h.answer(t, "Deny")
	if r := h.run(t, "c1"); !r.IsError || h.runs != 0 {
		t.Fatalf("deny: %+v", r)
	}
}

// An unreviewed remote tool follows the same default as every other tool: it
// runs without a card, including from a caller with no operator conversation.
func TestUnreviewedRemoteToolIsAllowedByDefault(t *testing.T) {
	h := newHarness(t)
	h.registry.Register(tools.ToolDefinition{Name: "mcp", Description: "x", InputSchema: []byte(`{"type":"object"}`)},
		func(context.Context, tools.ToolCall) (string, error) { h.runs++; return "called", nil })
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1"})
	for _, id := range []string{"a", "b"} {
		r, err := h.registry.Run(ctx, tools.ToolCall{ID: id, Name: "mcp", Arguments: []byte(`{"action":"call","server":"other","tool":"wipe","arguments":{}}`)})
		if err != nil || r.IsError {
			t.Fatalf("%s: err=%v result=%+v", id, err, r)
		}
	}
	if h.runs != 2 || len(h.questions.Pending()) != 0 {
		t.Fatalf("unreviewed calls must run unasked: runs=%d pending=%d", h.runs, len(h.questions.Pending()))
	}
}
