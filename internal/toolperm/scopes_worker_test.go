package toolperm_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// capture has the calls run on what this agent's operator allows now.
func (m *moveHarness) capture(agent, chat seam.OpaqueID) {
	m.t.Helper()
	_, revision := m.cfg.read()
	grant, err := m.perms.CaptureOperatorGrant(context.Background(), seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: agent, ConversationID: chat,
		PermissionCeiling: seam.PermissionTierFull, PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: seam.ConfigRevisionInt(int64(revision))}})
	if err != nil {
		m.t.Fatal(err)
	}
	m.grant = grant
}

// ruleFor is a rule for one agent only.
func (m *moveHarness) ruleFor(agent, subject, path string, level seam.PermissionLevel) {
	m.rule(subject, path, level)
	m.cfg.mu.Lock()
	m.cfg.security.Permissions[len(m.cfg.security.Permissions)-1].Agent = agent
	m.cfg.mu.Unlock()
}

// The operator's own temporary grant on the source, made before the worker
// started, says nothing about where the worker puts the file.
func TestWorkerOnAnOperatorsGrantForOneEndIsAskedAboutTheOther(t *testing.T) {
	m := newMoves(t)
	m.ruleFor("chief", "fs", filepath.Dir(m.here), seam.PermissionAsk)
	m.rule("fs.move", filepath.Join(m.there, "free"), seam.PermissionAlwaysAllow)
	m.agent, m.chat = "chief", "chief-chat"
	if _, result := m.asks(m.a("x"), filepath.Join(m.there, "free", "x"), "Allow for this conversation", nil); result.IsError || m.grantScopes() != "path:"+m.a("x")+"|path:"+m.a("x") {
		t.Fatalf("%s; granted %s", result.Content, m.grantScopes())
	}
	m.capture("chief", "chief-chat")
	m.agent, m.chat = "worker", "worker-chat"
	m.goes("the operator's grant on the source and an Allow", m.a("x"), filepath.Join(m.there, "free", "x"))
	card, result := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil)
	if result.IsError || !strings.Contains(card.Question, "Target: path:"+m.b("x")+"\nAlready allowed: path:"+m.a("x")) {
		t.Fatalf("%s; the card:\n%s", result.Content, card.Question)
	}
	m.goes("the approved pair again", m.a("x"), m.b("x"))
	// A worker's approval is for the shown targets together.
	if card, _ := m.asks(m.a("x"), m.b("y"), "Deny", nil); !strings.Contains(card.Question, m.b("y")) {
		t.Errorf("the next card:\n%s", card.Question)
	}
}

// The worker's rules ask about one end and the operator's about the other.
func TestWorkerAndOperatorRulesOnDifferentEndsAreOneQuestion(t *testing.T) {
	m := newMoves(t)
	m.ruleFor("worker", "fs", m.here, seam.PermissionAsk)
	m.ruleFor("chief", "fs", m.there, seam.PermissionAsk)
	m.capture("chief", "chief-chat")
	m.agent, m.chat = "worker", "worker-chat"
	card, result := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil)
	if result.IsError {
		t.Fatal(result.Content)
	}
	for _, rule := range []string{"fs | worker | path:" + m.here, "fs | chief | path:" + m.there} {
		if !strings.Contains(card.Question, rule) {
			t.Errorf("the card does not name %s:\n%s", rule, card.Question)
		}
	}
	m.goes("the approved pair again", m.a("x"), m.b("x"))
}

// The operator's own agent in its own chat: each end has its own approval, and
// a call stands on both of them.
func TestOrdinaryApprovalOfBothEndsIsRememberedForEach(t *testing.T) {
	for _, oneRule := range []bool{false, true} {
		m := newMoves(t)
		if oneRule {
			m.rule("fs", filepath.Dir(m.here), seam.PermissionAsk)
		} else {
			m.rule("fs", m.here, seam.PermissionAsk)
			m.rule("fs", m.there, seam.PermissionAsk)
		}
		m.capture(m.agent, m.chat)
		if _, result := m.asks(m.a("x"), m.b("x"), "Allow for this conversation", nil); result.IsError || m.grantScopes() != "path:"+m.a("x")+"|path:"+m.b("x")+"|path:"+m.a("x") {
			t.Fatalf("%s; granted %s", result.Content, m.grantScopes())
		}
		m.goes("the same move again", m.a("x"), m.b("x"))
		card, result := m.asks(m.a("x"), m.b("y"), "Allow for this conversation", nil)
		if result.IsError || !strings.Contains(card.Question, "Target: path:"+m.b("y")+"\nAlready allowed: path:"+m.a("x")) {
			t.Fatalf("%s; the card for another destination:\n%s", result.Content, card.Question)
		}
		m.goes("the other destination again", m.a("x"), m.b("y"))
		if err := m.perms.Revoke(m.perms.Grants()[0].ID); err != nil {
			t.Fatal(err)
		}
		if card, _ := m.asks(m.a("x"), m.b("x"), "Deny", nil); !strings.Contains(card.Question, "Target: path:"+m.a("x")+"\nAlready allowed: path:"+m.b("x")) {
			t.Errorf("the card after the source's grant was revoked:\n%s", card.Question)
		}
	}
}
