package toolperm_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// moveHarness calls fs move, which only counts, between files in the folders
// here and there. grant is what the calls run on, nil for none.
type moveHarness struct {
	*harness
	t           *testing.T
	perms       *toolperm.Authority
	here, there string
	agent       seam.OpaqueID
	chat        seam.OpaqueID
	grant       *seam.OperatorGrantSnapshot
}

func newMoves(t *testing.T) *moveHarness {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &moveHarness{harness: newHarness(t), t: t, here: filepath.Join(base, "here"), there: filepath.Join(base, "there"), agent: "agent-a", chat: "conv-1"}
	for _, folder := range []string{m.here, m.there} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if m.perms, err = toolperm.New(toolperm.Deps{Security: m.cfg.read, Questions: m.questions, Config: m.cfg}); err != nil {
		t.Fatal(err)
	}
	m.registry.SetPermissions(m.perms, nil)
	m.registry.Register(tools.ToolDefinition{Name: "fs", Description: "x", InputSchema: []byte(`{"type":"object"}`)},
		func(ctx context.Context, _ tools.ToolCall) (string, error) {
			if err := tools.CheckExecutionOperatorGrant(ctx); err != nil {
				return "", err
			}
			m.runs++
			return "moved", nil
		})
	return m
}

func (m *moveHarness) rule(subject, path string, level seam.PermissionLevel) {
	m.cfg.mu.Lock()
	defer m.cfg.mu.Unlock()
	m.cfg.security.Permissions = append(m.cfg.security.Permissions, seam.PermissionRule{Subject: subject, Agent: "*", Scope: "path:" + path, Level: level})
	m.cfg.revision++
}

func (m *moveHarness) a(name string) string { return filepath.Join(m.here, name) }
func (m *moveHarness) b(name string) string { return filepath.Join(m.there, name) }

func (m *moveHarness) start(ctx context.Context, from, to string) chan tools.ToolResult {
	raw, _ := json.Marshal(map[string]any{"action": "move", "source": from, "destination": to})
	call := tools.ToolCall{ID: "call-" + string(seam.NewOpaqueID()), Name: "fs", Arguments: raw}
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "op-1", StandingAgentID: m.agent,
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: m.chat}},
		OperatorGrant:  m.grant, CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		}})
	done := make(chan tools.ToolResult, 1)
	go func() {
		result, err := m.registry.Run(ctx, call)
		if err != nil {
			m.t.Error(err)
		}
		done <- result
	}()
	return done
}

// asks requires exactly one question and answers it; meanwhile runs first.
func (m *moveHarness) asks(from, to, label string, meanwhile func()) (askuser.Question, tools.ToolResult) {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := m.start(ctx, from, to)
	card := exactPending(m.t, m.questions)
	if meanwhile != nil {
		meanwhile()
	}
	m.answer(m.t, label)
	for {
		select {
		case result := <-done:
			return card, result
		case <-time.After(time.Millisecond):
			if len(m.questions.Pending()) != 0 {
				m.t.Fatal("one move asked twice")
			}
		}
	}
}

// goes requires that the move runs and asks nobody.
func (m *moveHarness) goes(why, from, to string) {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if result := <-m.start(ctx, from, to); result.IsError || result.Content != "moved" {
		m.t.Fatalf("%s: %s", why, result.Content)
	}
}

func (m *moveHarness) grantScopes() string {
	var scopes []string
	for _, grant := range m.perms.Grants() {
		scopes = append(scopes, grant.Scope)
	}
	return strings.Join(scopes, "|")
}

func option(card askuser.Question, label string) string {
	for _, o := range card.Options {
		if o.Label == label {
			return o.Description
		}
	}
	return ""
}

func TestAllowOnOneEndOfAMoveDoesNotOpenTheOther(t *testing.T) {
	for _, denied := range []string{"destination", "source"} {
		// Whose Deny it is: the agent's own, or for a worker the operator's, there
		// when the work was accepted, now, or both.
		for _, whose := range []string{"own", "operator", "accepted", "live"} {
			m := newMoves(t)
			open, closed := m.here, m.there
			if denied == "source" {
				open, closed = m.there, m.here
			}
			m.rule("fs.move", open, seam.PermissionAlwaysAllow)
			switch whose {
			case "own":
				m.rule("fs", closed, seam.PermissionDeny)
			case "live":
				m.capture("chief", "chief-chat")
				m.ruleFor("chief", "fs", closed, seam.PermissionDeny)
			default:
				m.ruleFor("chief", "fs", closed, seam.PermissionDeny)
				m.capture("chief", "chief-chat")
			}
			if whose == "accepted" {
				m.cfg.mu.Lock()
				m.cfg.security.Permissions = m.cfg.security.Permissions[:1]
				m.cfg.mu.Unlock()
			}
			if result := <-m.start(context.Background(), m.a("x"), m.b("x")); !result.IsError || m.runs != 0 {
				t.Errorf("a denied %s, %s rule: %s", denied, whose, result.Content)
			}
			m.goes("both ends in the open folder", filepath.Join(open, "x"), filepath.Join(open, "y"))
		}
	}
}

func TestAskOnOneEndIsAboutThatEnd(t *testing.T) {
	for _, asking := range []string{"destination", "source"} {
		m := newMoves(t)
		open, closed := m.here, m.there
		asked := m.b("x")
		if asking == "source" {
			open, closed, asked = m.there, m.here, m.a("x")
		}
		m.rule("fs.move", open, seam.PermissionAlwaysAllow)
		m.rule("fs", closed, seam.PermissionAsk)
		card, result := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil)
		if result.IsError {
			t.Fatal(result.Content)
		}
		if !strings.Contains(card.Question, "Target: path:"+asked+"\nAlready allowed: path:"+open) || !strings.Contains(option(card, "Always allow"), asked) {
			t.Errorf("the card is not about the %s:\n%s\n%+v", asking, card.Question, card.Options)
		}
		granted := "path:" + asked
		if asking == "source" { // for moving it, and for reading what goes along
			granted += "|" + granted
		}
		if got := m.grantScopes(); got != granted {
			t.Errorf("the %s asked, granted %s", asking, got)
		}
		m.goes("the same move again", m.a("x"), m.b("x"))

		m = newMoves(t)
		m.rule("fs", m.there, seam.PermissionAsk)
		if _, result := m.asks(m.a("x"), m.b("x"), "Always allow", nil); result.IsError {
			t.Fatal(result.Content)
		}
		if rules, _ := m.cfg.read(); len(rules.Permissions) != 2 || rules.Permissions[1].Scope != "path:"+m.b("x") {
			t.Errorf("saved %+v", rules.Permissions)
		}
		m.goes("the same move after Always allow", m.a("x"), m.b("x"))
	}
}

func TestAskOnBothEndsIsOneQuestion(t *testing.T) {
	for _, oneRule := range []bool{false, true} {
		for _, label := range []string{"Allow once", "Allow for this conversation", "Always allow", "Deny"} {
			m := newMoves(t)
			if oneRule {
				m.rule("fs", filepath.Dir(m.here), seam.PermissionAsk)
			} else {
				m.rule("fs", m.here, seam.PermissionAsk)
				m.rule("fs", m.there, seam.PermissionAsk)
			}
			before, revision := m.cfg.read()
			card, result := m.asks(m.a("x"), m.b("x"), label, nil)
			if result.IsError != (label == "Deny") {
				t.Fatalf("%s: %s", label, result.Content)
			}
			for _, shown := range []string{m.a("x"), m.b("x"), "path:" + map[bool]string{true: filepath.Dir(m.here), false: m.here}[oneRule] + "]", "path:" + map[bool]string{true: filepath.Dir(m.here), false: m.there}[oneRule] + "]"} {
				if !strings.Contains(card.Question, shown) {
					t.Errorf("the card does not show %s:\n%s", shown, card.Question)
				}
			}
			grants, both := m.grantScopes(), "path:"+m.a("x")+"|path:"+m.b("x")+"|path:"+m.a("x") // the source to move and to read
			after, now := m.cfg.read()
			switch label {
			case "Allow for this conversation":
				if grants != both {
					t.Errorf("granted %s", grants)
				}
				m.goes("the same move again", m.a("x"), m.b("x"))
			case "Always allow":
				if now != revision+1 || len(after.Permissions) != len(before.Permissions)+3 {
					t.Errorf("revision %d, was %d: %+v", now, revision, after.Permissions)
				}
				m.goes("the same move again", m.a("x"), m.b("x"))
			default:
				if grants != "" || now != revision {
					t.Errorf("%s remembered something: %s", label, grants)
				}
			}
			// No answer is about another file.
			if card, _ := m.asks(m.a("x"), m.b("other"), "Deny", nil); !strings.Contains(card.Question, m.b("other")) {
				t.Errorf("%s: the next card:\n%s", label, card.Question)
			}
		}
	}
}

func TestGrantOnOneEndDoesNotCoverTheOther(t *testing.T) {
	m := newMoves(t)
	m.rule("fs", m.here, seam.PermissionAsk)
	if _, result := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil); result.IsError {
		t.Fatal(result.Content)
	}
	m.rule("fs", m.there, seam.PermissionAsk)
	card, _ := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil)
	if !strings.Contains(card.Question, "Target: path:"+m.b("x")+"\nAlready allowed: path:"+m.a("x")) {
		t.Errorf("the card:\n%s", card.Question)
	}
	m.goes("both ends granted", m.a("x"), m.b("x"))
}

// A rule that comes to ask about the other end meanwhile was not shown.
func TestAnswerCountsOnlyForTheShownEnd(t *testing.T) {
	m := newMoves(t)
	m.rule("fs", m.there, seam.PermissionAsk)
	_, result := m.asks(m.a("x"), m.b("x"), "Allow once", func() { m.rule("fs", m.here, seam.PermissionAsk) })
	if !result.IsError || !strings.Contains(result.Content, "permissions changed") || m.runs != 0 {
		t.Errorf("a rule nobody was shown: %s", result.Content)
	}
}
