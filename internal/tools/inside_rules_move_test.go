package tools_test

import (
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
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
// links that lead to them, paths through a link in the folder and the folders above, also for a worker whose checkout
// stands for the operator's project folder: around the folder, in it, or where a
// move puts it.
func TestFolderGoesExactlyWhenADirectCallOnEachEntryDoes(t *testing.T) {
	for _, mode := range []struct {
		tier     seam.PermissionTier
		checkout string // in the project, empty for no worker
		enough   int    // of each outcome; a Project call takes longer
	}{{seam.PermissionTierFull, "", 25}, {seam.PermissionTierFull, ".", 25}, {seam.PermissionTierFull, "work/b", 25}, {seam.PermissionTierFull, "moved/b", 15},
		{seam.PermissionTierProject, "", 1}, {seam.PermissionTierProject, ".", 1}, {seam.PermissionTierProject, "work/b", 1}} {
		for _, action := range []string{"delete", "move"} {
			t.Run(fmt.Sprintf("%s/worker %s/%s", mode.tier, mode.checkout, action), func(t *testing.T) {
				c := &insideCase{decidedFixture: newDecidedFixture(t), action: action}
				c.tier, c.agent, c.work, c.moved = mode.tier, "sandy", c.at("work"), c.at("moved")
				operator := filepath.Join(filepath.Dir(c.project), "own", "operator")
				names := []string{"a/c/1.txt", "a/c/2.txt", "a/d/1.txt", "b/c/1.txt", "b/2.txt", "3.txt"}
				paths := []string{c.in("missing"), c.at("rule-link"), c.at("beside.txt")}
				for range 4 {
					paths = append(paths, c.project, filepath.Dir(operator), operator, c.at(mode.checkout))
				}
				writeFixtureFile(t, c.at("far/1.txt"), "far")
				through := func(link string) { paths = append(paths, link, filepath.Join(link, "1.txt")) }
				through(c.at("far"))
				through(c.at("over"))
				for _, root := range []string{c.work, c.moved} {
					way := filepath.Join(root, "b", "way")
					through(way)
					if seen := toolperm.OperatorPath(&seam.OperatorGrantSnapshot{WorkspaceRoot: operator, ExecutionWorkspaceRoot: c.at(mode.checkout)}, way); mode.checkout != "" && seen != way {
						through(seen)
						if root == c.work {
							writeFixtureFile(t, filepath.Join(filepath.Dir(seen), "1.txt"), "operator's")
							writeFixtureFile(t, filepath.Join(filepath.Dir(operator), "far", "1.txt"), "operator's")
							linkDir(t, filepath.Join(filepath.Dir(operator), "far"), seen)
						}
					}
					for _, name := range names {
						path := filepath.Join(root, filepath.FromSlash(name))
						paths = append(paths, path, path, filepath.Dir(path))
						seen := toolperm.OperatorPath(&seam.OperatorGrantSnapshot{WorkspaceRoot: operator, ExecutionWorkspaceRoot: c.at(mode.checkout)}, path)
						if mode.checkout != "" && seen != path {
							paths = append(paths, seen, seen, filepath.Dir(seen))
							if name != "b/2.txt" && (root == c.work || mode.checkout != ".") { // the operator has not everything
								writeFixtureFile(t, seen, "operator's")
							}
						}
					}
				}
				writeFixtureFile(t, c.at("beside.txt"), "beside")
				linkDir(t, c.in("a/d"), c.at("rule-link"))
				linkDir(t, c.in("b/way"), c.at("over")) // to far, by the link in the folder
				went, stayed := 0, 0
				for round := uint64(0); round < 300 && min(went, stayed) < mode.enough; round++ {
					for _, name := range names {
						writeFixtureFile(t, c.in(name), "body")
					}
					if _, err := os.Lstat(c.in("b/way")); err != nil {
						linkDir(t, c.at("far"), c.in("b/way"))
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
					if mode.checkout != "" {
						c.asWorker(operator, c.at(mode.checkout))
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
						if err := os.RemoveAll(c.work); err != nil {
							t.Fatal(err)
						}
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
