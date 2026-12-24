package fs

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// yesRules answers every card with yes, once.
type yesRules struct {
	*toolperm.Authority
	asked int
}

func (y *yesRules) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	y.asked++
	return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
}

// newReadRuled is a project where the only rule is one on reading that names no
// path, none for an empty level.
func newReadRuled(t *testing.T, level seam.PermissionLevel) (*swapFixture, *yesRules) {
	s := newRuledFixture(t)
	s.rules = nil
	if level != "" {
		s.rules = []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "*", Level: level}}
	}
	yes := &yesRules{Authority: s.authority}
	s.registry.SetPermissions(yes, nil)
	s.enterTool = func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { return nil }, nil
	}
	return s, yes
}

func moveArgs(source, destination string, copied bool) map[string]any {
	return map[string]any{"action": "move", "source": source, "destination": destination, "copy": copied}
}

func TestReadRuleOnEverythingDecidesWhatAMoveTakes(t *testing.T) {
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk, seam.PermissionAlwaysAllow, ""} {
		for _, take := range []struct {
			name, source string
			copied, link bool
		}{{"file", "in/f.txt", false, false}, {"copy", "in/f.txt", true, false}, {"folder", "in/g", false, false}, {"link", "x/way", false, true}} {
			t.Run(string(level)+"/"+take.name, func(t *testing.T) {
				s, yes := newReadRuled(t, level)
				s.link("in", "x/way")
				result := s.call(seam.PermissionTierFull, moveArgs(take.source, "src/new", take.copied))
				refused, asked := level == seam.PermissionDeny && !take.link, 0
				if level == seam.PermissionAsk && !take.link {
					asked = 1
				}
				if result.IsError != refused || yes.asked != asked {
					t.Errorf("asked %d times: %s", yes.asked, result.Content)
				}
				if refused && !strings.Contains(result.Content, "[fs.read |") {
					t.Errorf("not by the rule on reading: %s", result.Content)
				}
				_, there := os.Lstat(s.at("src/new"))
				_, left := os.Lstat(s.at(take.source))
				if (there == nil) == refused || (left == nil) != (refused || take.copied) {
					t.Errorf("at the new place: %v, at the old: %v", there, left)
				}
			})
		}
	}
}
