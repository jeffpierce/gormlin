package tools_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A rule denies a file by one of its names. While the rules are asked about its
// other name, another file is there; before and after, it is the denied one.
func TestRulesJudgeTheFileThatWasSeen(t *testing.T) {
	const secret = "SECRET inside"
	actions := map[string]map[string]any{
		"read":          {"action": "read", "path": "a/alias.txt"},
		"search a file": {"action": "search", "directory": "a/alias.txt", "pattern": "SECRET"},
		"search":        {"action": "search", "directory": "a", "pattern": "SECRET"},
		"copy":          {"action": "move", "source": "a/alias.txt", "destination": "from/n.txt", "copy": true},
		"move":          {"action": "move", "source": "a/alias.txt", "destination": "from/n.txt"},
		"delete":        {"action": "delete", "path": "a/alias.txt"},
		"append":        {"action": "write", "path": "a/alias.txt", "content": "+", "append": true},
		"edit":          {"action": "edit", "path": "a/alias.txt", "edits": []any{map[string]any{"search": "inside", "replace": "edited"}}},
	}
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject, seam.PermissionTierFull} {
		for name, args := range actions {
			reads := name == "read" || strings.HasPrefix(name, "search")
			if tier == seam.PermissionTierPlan && !reads {
				continue
			}
			t.Run(string(tier)+"/"+name, func(t *testing.T) {
				f := newDecidedFixture(t)
				f.tier = tier
				writeFixtureFile(t, f.at("other/secret.txt"), secret)
				if err := os.Link(f.at("other/secret.txt"), f.at("a/alias.txt")); err != nil {
					t.Skip(err)
				}
				f.rule("fs", f.at("other/secret.txt"), seam.PermissionDeny)
				writeFixtureFile(t, f.at("spare.txt"), "plain")
				before := contentsOf(t, f.project)
				judged := 0
				f.whileJudged = func() func() {
					judged++
					f.must(os.Rename(f.at("a/alias.txt"), f.at("aside.txt")))
					f.must(os.Rename(f.at("spare.txt"), f.at("a/alias.txt")))
					return func() {
						f.must(os.Rename(f.at("a/alias.txt"), f.at("spare.txt")))
						f.must(os.Rename(f.at("aside.txt"), f.at("a/alias.txt")))
					}
				}
				result := f.call("fs", args)
				if judged == 0 {
					t.Fatalf("the rules were not asked: %s", result.Content)
				}
				if name != "search" && !result.IsError || strings.Contains(result.Content, secret) {
					t.Errorf("the denied file was used: %s", result.Content)
				}
				if now := contentsOf(t, f.project); now != before {
					t.Errorf("files changed:\n%s\nwas:\n%s", now, before)
				}
			})
		}
	}
}
