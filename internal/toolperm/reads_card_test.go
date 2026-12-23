package toolperm_test

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A rule on reading asks about a move for what the move takes along. The card
// is about reading that, and so is what an answer saves.
func TestAskOnReadingIsAskedForAMove(t *testing.T) {
	for _, label := range []string{"Allow for this conversation", "Always allow"} {
		m := newMoves(t)
		m.rule("fs.read", m.here, seam.PermissionAsk)
		m.goes("into the folder that asks", m.b("y"), m.a("y"))
		card, result := m.asks(m.a("x"), m.b("x"), label, nil)
		if result.IsError {
			t.Fatal(result.Content)
		}
		if !strings.Contains(card.Question, "Target: path:"+m.a("x")+"\nAlready allowed: path:"+m.b("x")+"\n") || !strings.Contains(option(card, "Always allow"), "Saved rule: fs.read for agent-a on path:"+m.a("x")) {
			t.Errorf("the card:\n%s\n%+v", card.Question, card.Options)
		}
		m.goes("the same move again", m.a("x"), m.b("x"))
	}
}
