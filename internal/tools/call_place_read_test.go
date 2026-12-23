package tools_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

var unboundedTiers = []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierFull}

// placeFixture is a project at tier where fs is denied on other. a/d/y.txt can
// be read, from/way is a link to the folder a/d, and f holds a link d into the
// denied folder.
func placeFixture(t testing.TB, tier seam.PermissionTier) *decidedFixture {
	f := newDecidedFixture(t)
	f.tier = tier
	f.rule("fs", f.at("other"), seam.PermissionDeny)
	linkDir(t, f.at("a/d"), f.at("from/way"))
	writeFixtureFile(t, f.at("f/f.txt"), "f")
	linkDir(t, f.at("other/d"), f.at("f/d"))
	return f
}

// must panics: a swap can run in the tool's goroutine, where Fatal would leave
// the call waiting for ever. The registry turns a panic into a failed call.
func (f *decidedFixture) must(err error) {
	if err != nil {
		panic(err)
	}
}

// relink puts the folder at path aside and has its name lead to target.
func (f *decidedFixture) relink(path, target string) {
	f.must(os.Rename(f.at(path), f.at(path+"-aside")))
	f.must(makeLink(f.at(target), f.at(path)))
}

func (f *decidedFixture) hasFileLinks() bool {
	probe := f.at("probe")
	defer os.Remove(probe)
	return os.Symlink(f.at("a/x.txt"), probe) == nil
}

func (f *decidedFixture) read(path string) tools.ToolResult {
	return f.call("fs", map[string]any{"action": "read", "path": path})
}

// swapMoments are when a swap can come: between the look at the path and the rules,
// while the operator is asked, and between the decision and the tool.
var swapMoments = map[string]func(f *decidedFixture, swap func()){
	"before the rules":   func(f *decidedFixture, swap func()) { f.beforeRules = swap },
	"after the decision": func(f *decidedFixture, swap func()) { f.afterDecision = func() { f.afterDecision = nil; swap() } },
	"while asked": func(f *decidedFixture, swap func()) {
		f.rule("fs.read", f.at("a"), seam.PermissionAsk)
		f.duringAsk = func() { f.duringAsk = nil; swap() }
	},
}

func (f *decidedFixture) requireReplaced(what string, result tools.ToolResult) {
	f.t.Helper()
	if strings.Contains(result.Content, otherBody) {
		f.t.Errorf("%s: denied text was returned: %s", what, result.Content)
	}
	if !result.IsError || !strings.Contains(result.Content, "was replaced by something else while it was being used") ||
		!strings.Contains(result.Content, "Try again") || strings.Contains(result.Content, "project mode") {
		f.t.Errorf("%s: %s", what, result.Content)
	}
	if result.Failure == nil || result.Failure.Kind != tools.FailureRefused || result.Failure.ReadPathClass != tools.ReadPathReplaced || result.Failure.ReadCause == "" {
		f.t.Errorf("%s: failure %+v", what, result.Failure)
	}
}

// Nothing but the file the rules decided about is read, whatever the path leads
// to by then.
func TestReadInPlanAndFullOpensOnlyWhatWasDecided(t *testing.T) {
	swaps := []struct {
		name, path string
		swap       func(f *decidedFixture)
	}{
		{"a folder in the path", "a/d/y.txt", func(f *decidedFixture) { f.relink("a/d", "other/d") }},
		{"a folder in the path by fs.move", "a/d/y.txt", func(f *decidedFixture) {
			tier := f.tier
			f.tier = seam.PermissionTierFull
			for _, move := range [][2]string{{"a", "a-aside"}, {"f", "a"}} {
				if result := f.call("fs", map[string]any{"action": "move", "source": move[0], "destination": move[1]}); result.IsError {
					panic(result.Content)
				}
			}
			f.tier = tier
		}},
		{"a link in the path", "from/way/y.txt", func(f *decidedFixture) {
			f.must(os.Remove(f.at("from/way")))
			f.must(makeLink(f.at("other/d"), f.at("from/way")))
		}},
		{"the file for a link", "a/d/y.txt", func(f *decidedFixture) {
			f.must(os.Remove(f.at("a/d/y.txt")))
			f.must(os.Symlink(f.at("other/d/y.txt"), f.at("a/d/y.txt")))
		}},
		{"the file for another name of a denied one", "a/d/y.txt", func(f *decidedFixture) {
			f.rule("fs.read", f.at("other/d/y.txt"), seam.PermissionDeny)
			f.must(os.Remove(f.at("a/d/y.txt")))
			f.must(os.Link(f.at("other/d/y.txt"), f.at("a/d/y.txt")))
		}},
		{"its folder for another folder", "a/d/y.txt", func(f *decidedFixture) {
			f.must(os.Rename(f.at("a/d"), f.at("d-aside")))
			f.must(os.Mkdir(f.at("a/d"), 0o755))
			f.must(os.WriteFile(f.at("a/d/y.txt"), []byte(otherBody), 0o600))
		}},
	}
	for _, tier := range unboundedTiers {
		for moment, at := range swapMoments {
			for _, swap := range swaps {
				t.Run(strings.Join([]string{string(tier), moment, swap.name}, "/"), func(t *testing.T) {
					if moment == "before the rules" && strings.HasPrefix(swap.name, "the file for another name") {
						t.Skip("the rules see the denied file itself")
					}
					f := placeFixture(t, tier)
					if swap.name == "the file for a link" && !f.hasFileLinks() {
						t.Skip("no file symlinks here")
					}
					swapped := false
					at(f, func() { swapped = true; swap.swap(f) })
					result := f.read(swap.path)
					if !swapped {
						t.Fatalf("nothing was swapped: %s", result.Content)
					}
					f.requireReplaced("read", result)
				})
			}
		}
	}
}

// The other formats are read from the same open file.
func TestReadOfAnImageOrPDFOpensOnlyWhatWasDecided(t *testing.T) {
	for _, name := range []string{"y.png", "y.pdf", "y.bin"} {
		f := placeFixture(t, seam.PermissionTierFull)
		writeFixtureFile(t, f.at("a/d/"+name), "inside")
		writeFixtureFile(t, f.at("other/d/"+name), otherBody)
		f.afterDecision = func() { f.relink("a/d", "other/d") }
		f.requireReplaced(name, f.read("a/d/"+name))
	}
}

func TestReadInPlanAndFullFollowsLinksInUse(t *testing.T) {
	for _, tier := range unboundedTiers {
		f := placeFixture(t, tier)
		paths := []string{"a/d/y.txt", "from/way/y.txt", f.at("from/way/y.txt"), "from/../a/./d/y.txt"}
		if err := os.Symlink(f.at("a/d/y.txt"), f.at("from/file-link")); err == nil {
			paths = append(paths, "from/file-link")
		}
		if runtime.GOOS == "windows" {
			paths = append(paths, `\\?\`+f.at("a/d/y.txt"), strings.ToUpper(f.at("a/d/y.txt")))
		}
		for _, path := range paths {
			if result := f.read(path); result.IsError || !strings.Contains(result.Content, "decided inside") {
				t.Errorf("%s %s: %s", tier, path, result.Content)
			}
		}
		if result := f.read("a/d/none.txt"); !result.IsError || strings.Contains(result.Content, "replaced") {
			t.Errorf("%s: a missing file: %s", tier, result.Content)
		}
	}
}

// An editor saves by putting a new file in the place of the old one, or by
// writing it again after a delete. The rules are asked again about the new one.
func TestReadInPlanAndFullTakesAFileSavedSinceTheDecision(t *testing.T) {
	for _, tier := range unboundedTiers {
		for moment, at := range swapMoments {
			for _, missing := range []bool{false, true} {
				f := placeFixture(t, tier)
				if missing {
					f.must(os.Remove(f.at("a/d/y.txt")))
				}
				at(f, f.saveOver("a/d/y.txt", "saved anew"))
				if result := f.read("a/d/y.txt"); result.IsError || !strings.Contains(result.Content, "saved anew") {
					t.Errorf("%s %s missing=%t: %s", tier, moment, missing, result.Content)
				}
				if want := map[bool]int{true: 1}[moment == "while asked"]; f.asked != want {
					t.Errorf("%s %s: asked %d times", tier, moment, f.asked)
				}
			}
		}
	}
}

// The fs tools do not know ~ as the home folder, so the rules must not either.
func TestRulesSeeTheTildeFolderTheToolsUse(t *testing.T) {
	f := placeFixture(t, seam.PermissionTierFull)
	linkDir(t, f.at("other"), f.at("~"))
	if result := f.read("~/x.txt"); !result.IsError || strings.Contains(result.Content, otherBody) {
		t.Errorf("read: %s", result.Content)
	}
	if result := f.call("fs", map[string]any{"action": "write", "path": "~/new.txt", "content": "new"}); !result.IsError {
		t.Errorf("write: %s", result.Content)
	}
}

// A worker's checkout is judged as the operator's project, link targets too.
func TestReadInACheckoutOpensOnlyWhatWasDecided(t *testing.T) {
	for _, tier := range unboundedTiers {
		for _, swapped := range []bool{false, true} {
			f := newDecidedFixture(t)
			f.tier, f.agent = tier, "sandy"
			operator := filepath.Join(filepath.Dir(f.project), "own", "operator")
			writeFixtureFile(t, f.at("a/secret/in/y.txt"), otherBody)
			f.astra("fs", filepath.Join(operator, "secret"), seam.PermissionDeny)
			f.asWorker(operator, f.at("a"))
			if result := f.read("a/secret/in/y.txt"); !result.IsError {
				t.Fatalf("the rule does not reach the checkout: %s", result.Content)
			}
			if swapped {
				f.afterDecision = func() { f.relink("a/d", "a/secret/in") }
				f.requireReplaced(string(tier), f.read("a/d/y.txt"))
			} else if result := f.read("a/d/y.txt"); result.IsError || !strings.Contains(result.Content, "decided inside") {
				t.Errorf("%s: %s", tier, result.Content)
			}
		}
	}
}

// A share is reached by the network, and the system names a file there its own way.
func TestReadOverTheNetworkWithARule(t *testing.T) {
	f := placeFixture(t, seam.PermissionTierFull)
	volume := filepath.VolumeName(f.project)
	if len(volume) != 2 {
		t.Skip("no Windows drive")
	}
	share := func(path string) string { return `\\localhost\` + volume[:1] + "$" + f.at(path)[2:] }
	if _, err := os.Stat(share("a/d/y.txt")); err != nil {
		t.Skipf("no administrative share here: %v", err)
	}
	if result := f.read(share("a/d/y.txt")); result.IsError || !strings.Contains(result.Content, "decided inside") {
		t.Errorf("read: %s", result.Content)
	}
	f.afterDecision = f.saveOver("a/d/y.txt", "saved anew")
	if result := f.read(share("a/d/y.txt")); result.IsError || !strings.Contains(result.Content, "saved anew") {
		t.Errorf("a saved file: %s", result.Content)
	}
}

func TestReplacedReadIsLoggedOnce(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	f := placeFixture(t, seam.PermissionTierFull)
	f.afterDecision = func() { f.relink("a/d", "other/d") }
	var log bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	f.requireReplaced("read", f.read("a/d/y.txt"))
	var lines []string
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, "decision=refused") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("%d lines:\n%s", len(lines), log.String())
	}
	for _, want := range []string{"action=read", "operation_id=op", "read_path_class=replaced", "read_cause=", "module=tools.fs"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("no %s in %s", want, lines[0])
		}
	}
}
