package fs

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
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

// Another program puts a plain file in the place of a link after the call was
// decided about the link. Nobody asked whether that file may be read.
func TestReadRuleOnEverythingHoldsAMoveToItsLink(t *testing.T) {
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
		for _, step := range []string{"decided", "checked", "judged"} {
			for _, copied := range []bool{false, true} {
				name := string(level) + "/" + step + "/move"
				if copied {
					name = string(level) + "/" + step + "/copy"
				}
				t.Run(name, func(t *testing.T) {
					s, _ := newReadRuled(t, level)
					target := "in"
					if copied {
						s.needFileLinks()
						target = "in/f.txt"
						s.linkFile(target, "x/way")
					} else {
						s.link(target, "x/way")
					}
					swapped := false
					swap := func(at string) {
						if at == step {
							s.check(os.Remove(s.at("x/way")))
							s.write("x/way", hiddenBody)
							swapped = true
						}
					}
					s.decided = func() { swap("decided") }
					testHookMutation = swap
					t.Cleanup(func() { testHookMutation = nil })
					result := s.call(seam.PermissionTierFull, moveArgs("x/way", "src/way", copied))
					body, _ := os.ReadFile(s.at("src/way"))
					if string(body) == hiddenBody {
						t.Errorf("the file nobody was asked about went: %s", result.Content)
					}
					if copied && level == seam.PermissionDeny {
						if swapped || !result.IsError {
							t.Errorf("a copy reads what the link leads to: %s", result.Content)
						}
						return
					}
					if !swapped {
						t.Fatalf("nothing was swapped: %s", result.Content)
					}
					if body, err := os.ReadFile(s.at("x/way")); err != nil || string(body) != hiddenBody {
						t.Errorf("the file did not stay: %q %v", body, err)
					}
					// From "checked" on a copy has the decided file open.
					if copied && step != "decided" {
						if result.IsError || string(body) != "mine f" {
							t.Errorf("the decided file was not copied: %q %s", body, result.Content)
						}
					} else if !result.IsError {
						t.Errorf("it was not refused: %s", result.Content)
					}
				})
			}
		}
	}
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
				held := false
				s.registry.RegisterRich(FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
					held = tools.DecidedByRules(ctx, s.at(take.source))
					return Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: s.p, Source: "test"}), nil, call.Arguments)
				})
				result := s.call(seam.PermissionTierFull, moveArgs(take.source, "src/new", take.copied))
				closed := level == seam.PermissionDeny || level == seam.PermissionAsk
				refused, asked := level == seam.PermissionDeny && !take.link, 0
				if level == seam.PermissionAsk && !take.link {
					asked = 1
				}
				if result.IsError != refused || yes.asked != asked || held != (closed && !refused) {
					t.Errorf("asked %d times, held to the place %v: %s", yes.asked, held, result.Content)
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
