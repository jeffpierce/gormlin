package tools_test

import (
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A move also puts every entry at a new path, where a rule can wait for it.
func TestFolderIsNotMovedOntoADeniedPath(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		if c.action != "move" {
			return
		}
		c.rule("fs", filepath.Join(c.moved, "deep", "x", "one.txt"), seam.PermissionDeny)
		c.refuses("a denied path in the destination")
	})
}

// The tool copies no folder, and replaces none that has something in it.
func TestCopyOrOverwriteOfAFolderChangesNothing(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		if c.action != "move" {
			return
		}
		writeFixtureFile(c.t, filepath.Join(c.moved, "new.txt"), "new")
		c.rule("fs", c.in("deep/x/secret"), seam.PermissionDeny)
		before := contentsOf(c.t, c.work, c.moved)
		for name, args := range map[string]map[string]any{
			"copy a folder":           {"source": c.work, "destination": c.moved + "2", "copy": true},
			"copy a folder over one":  {"source": c.moved, "destination": c.work, "copy": true, "overwrite": true},
			"copy a file over one":    {"source": filepath.Join(c.moved, "new.txt"), "destination": c.work, "copy": true, "overwrite": true},
			"move a folder over one":  {"source": c.moved, "destination": c.work, "overwrite": true},
			"move a file over one":    {"source": filepath.Join(c.moved, "new.txt"), "destination": c.work, "overwrite": true},
			"move a folder to a name": {"source": c.moved, "destination": c.work},
		} {
			args["action"] = "move"
			if result := c.call("fs", args); !result.IsError {
				c.t.Errorf("%s worked: %s", name, result.Content)
			}
			if after := contentsOf(c.t, c.work, c.moved); after != before {
				c.t.Fatalf("%s changed files:\n%s\nwas:\n%s", name, after, before)
			}
		}
	})
}

// A folder goes exactly when a direct call on every entry in it goes through
// without asking. Random rules on folders, files, second names, missing paths
// and links that lead to them, also for a worker whose checkout stands for the
// operator's project folder.
func TestFolderGoesExactlyWhenADirectCallOnEachEntryDoes(t *testing.T) {
	for _, mode := range []struct {
		tier   seam.PermissionTier
		worker bool
		enough int // of each outcome; a Project call takes longer
	}{{seam.PermissionTierFull, false, 25}, {seam.PermissionTierFull, true, 25}, {seam.PermissionTierProject, false, 1}, {seam.PermissionTierProject, true, 1}} {
		for _, action := range []string{"delete", "move"} {
			t.Run(fmt.Sprintf("%s/worker %t/%s", mode.tier, mode.worker, action), func(t *testing.T) {
				c := &insideCase{decidedFixture: newDecidedFixture(t), action: action}
				c.tier, c.agent, c.work, c.moved = mode.tier, "sandy", c.at("work"), c.at("moved")
				operator := filepath.Join(filepath.Dir(c.project), "operator")
				names := []string{"a/c/1.txt", "a/c/2.txt", "a/d/1.txt", "b/c/1.txt", "b/2.txt", "3.txt"}
				paths := []string{c.in("missing"), c.at("rule-link"), c.at("beside.txt")}
				for _, root := range []string{c.work, c.moved, filepath.Join(operator, "work"), filepath.Join(operator, "moved")} {
					for _, name := range names {
						path := filepath.Join(root, filepath.FromSlash(name))
						paths = append(paths, path, path, filepath.Dir(path))
					}
				}
				for _, name := range names {
					writeFixtureFile(t, filepath.Join(operator, "work", filepath.FromSlash(name)), "operator's")
				}
				writeFixtureFile(t, c.at("beside.txt"), "beside")
				linkDir(t, c.in("a/d"), c.at("rule-link"))
				went, stayed := 0, 0
				for round := uint64(0); round < 300 && min(went, stayed) < mode.enough; round++ {
					for _, name := range names {
						writeFixtureFile(t, c.in(name), "body")
					}
					if _, err := os.Lstat(c.in("hard.txt")); err != nil {
						if err := os.Link(c.at("beside.txt"), c.in("hard.txt")); err != nil {
							t.Fatal(err)
						}
					}
					random := rand.New(rand.NewPCG(round, 11))
					pick := func(from ...string) string { return from[random.IntN(len(from))] }
					c.rules = nil
					for range 1 + random.IntN(4) {
						c.rules = append(c.rules, seam.PermissionRule{Subject: pick("*", "fs", "fs."+action, "fs.read"), Agent: pick("*", "sandy", "astra"),
							Scope: "path:" + pick(paths...), Level: seam.PermissionLevel(pick(string(seam.PermissionDeny), string(seam.PermissionDeny), string(seam.PermissionAsk), string(seam.PermissionAlwaysAllow)))})
					}
					if went >= mode.enough { // on to folders that stay
						c.rule("fs", c.in(pick(names...)), seam.PermissionDeny)
					}
					if mode.worker {
						c.grant = &seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: "astra", ConversationID: "chat", PermissionCeiling: mode.tier,
							PermissionTier: seam.ResolvedPermissionTier{Tier: mode.tier, ConfigRevision: seam.ConfigRevisionInt(1)},
							SecurityRules:  c.rules, WorkspaceRoot: operator, ExecutionWorkspaceRoot: c.project}
					}
					direct := func(rel string) bool {
						c.asked, c.decideOnly = 0, true
						result := c.call("fs", c.args(filepath.Join(c.work, rel), filepath.Join(c.moved, rel)))
						c.decideOnly = false
						return !result.IsError && c.asked == 0
					}
					if !direct("") {
						continue
					}
					want, denied := true, ""
					if err := filepath.WalkDir(c.work, func(path string, _ fs.DirEntry, err error) error {
						rel, _ := filepath.Rel(c.work, path)
						if err == nil && rel != "." && want && !direct(rel) {
							want, denied = false, rel
						}
						return err
					}); err != nil {
						t.Fatal(err)
					}
					result := c.run()
					if result.IsError == want {
						t.Errorf("round %d: refused=%t, but a direct call on %q says otherwise: %s; rules %s", round, result.IsError, denied, result.Content, fmt.Sprint(c.rules))
					}
					if err := os.RemoveAll(c.moved); err != nil {
						t.Fatal(err)
					}
					if want {
						went++
					} else {
						stayed++
					}
				}
				if min(went, stayed) < mode.enough {
					t.Fatalf("%d went and %d stayed: the rules decided too little", went, stayed)
				}
				t.Logf("%d went, %d stayed", went, stayed)
			})
		}
	}
}
