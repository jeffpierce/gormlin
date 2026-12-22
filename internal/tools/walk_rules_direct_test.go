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

// A search shows a file exactly when a direct search of that file goes through
// without asking. Random rules on folders, files, links and missing paths,
// also for a worker whose checkout stands for the operator's project folder.
func TestWalkShowsExactlyWhatADirectCallAllows(t *testing.T) {
	for _, mode := range []struct {
		name   string
		tier   seam.PermissionTier
		worker bool
		rounds uint64
	}{{"full", seam.PermissionTierFull, false, 60}, {"plan worker", seam.PermissionTierPlan, true, 60}, {"project", seam.PermissionTierProject, false, 6}} {
		t.Run(mode.name, func(t *testing.T) {
			f := newDecidedFixture(t)
			f.tier, f.agent = mode.tier, "sandy"
			operator := filepath.Join(filepath.Dir(f.project), "operator")
			paths := []string{f.at("work/missing"), f.at("work")}
			for _, root := range []string{f.at("work"), filepath.Join(operator, "work")} {
				for _, name := range []string{"a/c/1.txt", "a/c/2.txt", "a/d/1.txt", "b/c/1.txt", "b/2.txt", "3.txt"} {
					path := filepath.Join(root, filepath.FromSlash(name))
					writeFixtureFile(t, path, "needle")
					paths = append(paths, path, filepath.Dir(path))
				}
			}
			if err := os.Link(f.at("work/b/c/1.txt"), f.at("work/hard.txt")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.at("work/a/c/1.txt"), f.at("work/soft.txt")); err != nil {
				t.Logf("no file symlinks here: %v", err)
			}
			linkDir(t, f.at("work/a/d"), f.at("rule-link"))
			paths = append(paths, f.at("rule-link"))
			var files []string
			if err := filepath.WalkDir(f.at("work"), func(path string, entry fs.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					files = append(files, path)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			compared, left := 0, 0
			for round := range mode.rounds {
				random := rand.New(rand.NewPCG(round, 7))
				pick := func(from ...string) string { return from[random.IntN(len(from))] }
				f.rules = nil
				for range 1 + random.IntN(5) {
					f.rules = append(f.rules, seam.PermissionRule{Subject: pick("*", "fs", "fs.search", "fs.list"), Agent: pick("*", "sandy", "astra"),
						Scope: "path:" + pick(paths...), Level: seam.PermissionLevel(pick(string(seam.PermissionDeny), string(seam.PermissionDeny), string(seam.PermissionAsk), string(seam.PermissionAlwaysAllow)))})
				}
				if mode.worker {
					f.grant = &seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: "astra", ConversationID: "chat", PermissionCeiling: mode.tier,
						PermissionTier: seam.ResolvedPermissionTier{Tier: mode.tier, ConfigRevision: seam.ConfigRevisionInt(1)},
						SecurityRules:  f.rules, WorkspaceRoot: operator, ExecutionWorkspaceRoot: f.project}
				}
				direct := func(path string) bool {
					f.asked = 0
					result := f.call("fs", map[string]any{"action": "search", "directory": path, "pattern": "needle"})
					return !result.IsError && f.asked == 0
				}
				if !direct(f.at("work")) {
					continue
				}
				got := f.walk("search", "work")
				for _, path := range files {
					rel, _ := filepath.Rel(f.project, path)
					if want := direct(path); got.shown[filepath.ToSlash(rel)] != want {
						t.Errorf("round %d: %s shown=%t, a direct call says %t; rules %s", round, rel, !want, want, fmt.Sprint(f.rules))
					} else if !want {
						left++
					}
					compared++
				}
			}
			if compared == 0 || left == 0 {
				t.Fatalf("compared %d files, %d left out: the rules decided nothing", compared, left)
			}
			t.Logf("compared %d files, %d left out", compared, left)
		})
	}
}
