package toolperm_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn that runs on an operator's accepted rules keeps their Ask after
// Always allow is saved. The saved rule is the answer, not a change to refuse.
func TestAlwaysAllowRunsTheMoveItAnswers(t *testing.T) {
	for _, worker := range []bool{false, true} {
		for _, where := range []string{"folder", "both folders", "file"} {
			m := newMoves(t)
			switch where {
			case "folder":
				m.rule("fs", m.there, seam.PermissionAsk)
			case "both folders":
				m.rule("fs", filepath.Dir(m.here), seam.PermissionAsk)
			case "file":
				m.rule("fs.move", m.b("x"), seam.PermissionAsk)
			}
			if worker {
				m.capture("chief", "chief-chat")
			} else {
				m.capture(m.agent, m.chat)
			}
			if _, result := m.asks(m.a("x"), m.b("x"), "Always allow", nil); result.IsError || m.runs != 1 {
				t.Errorf("%s, worker %v: %d moves, %s", where, worker, m.runs, result.Content)
			}
		}
	}
}

// An operator's rule that comes to ask meanwhile was not on the card.
func TestAlwaysAllowDoesNotAnswerARuleItDidNotShow(t *testing.T) {
	m := newMoves(t)
	m.rule("fs", m.there, seam.PermissionAsk)
	m.capture("chief", "chief-chat")
	_, result := m.asks(m.a("x"), m.b("x"), "Always allow", func() { m.ruleFor("chief", "fs", m.here, seam.PermissionAsk) })
	if !result.IsError || m.runs != 0 {
		t.Errorf("%d moves, %s", m.runs, result.Content)
	}
}

// A Deny saved while the card is open stands: on the same target the answer
// would replace it, on a folder around it the answer would outrank it.
func TestAlwaysAllowOnAnOldCardLeavesANewDeny(t *testing.T) {
	for _, late := range []bool{false, true} { // when the answer is being saved already
		for _, end := range []string{"source", "destination"} {
			for _, folder := range []bool{false, true} {
				m := newMoves(t)
				m.rule("fs", filepath.Dir(m.here), seam.PermissionAsk)
				denied := map[string]string{"source": m.a("x"), "destination": m.b("x")}[end]
				deny := func() { m.ruleFor("agent-a", "fs.move", denied, seam.PermissionDeny) }
				if folder {
					deny = func() { m.rule("fs", filepath.Dir(denied), seam.PermissionDeny) }
				}
				if late {
					m.cfg.saving, deny = deny, nil
				}
				_, result := m.asks(m.a("x"), m.b("x"), "Always allow", deny)
				if !result.IsError || !strings.Contains(result.Content, "permissions changed") || m.runs != 0 {
					t.Errorf("%s, folder %v, late %v: %d moves, %s", end, folder, late, m.runs, result.Content)
				}
				if rules, _ := m.cfg.read(); len(rules.Permissions) != 2 || rules.Permissions[1].Level != seam.PermissionDeny {
					t.Errorf("%s, folder %v, late %v: saved %+v", end, folder, late, rules.Permissions)
				}
			}
		}
	}
}
