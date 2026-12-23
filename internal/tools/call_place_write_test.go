package tools_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// changes are the actions of decidedActions that change something.
func changes() []decidedAction {
	var out []decidedAction
	for _, action := range decidedActions() {
		if name := action.args["action"]; name != "read" && name != "list" && name != "search" {
			out = append(out, action)
		}
	}
	for _, folder := range []decidedAction{
		{"append new", map[string]any{"action": "write", "path": "a/new.txt", "content": "new", "append": true}, "a/new.txt", "new"},
		{"move folder from", map[string]any{"action": "move", "source": "a/d", "destination": "from/d"}, "from/d/y.txt", "decided inside"},
		{"move folder to", map[string]any{"action": "move", "source": "from/g", "destination": "a/g"}, "a/g/z.txt", "folder inside"},
		{"move into missing folder", map[string]any{"action": "move", "source": "from/s.txt", "destination": "a/p/new.txt"}, "a/p/new.txt", "source inside"},
	} {
		out = append(out, folder)
	}
	return out
}

// changeFixture is a project in Full where fs is denied on other.
func changeFixture(t testing.TB) *decidedFixture {
	f := newDecidedFixture(t)
	f.tier = seam.PermissionTierFull
	f.rule("fs", f.at("other"), seam.PermissionDeny)
	writeFixtureFile(t, f.at("from/g/z.txt"), "folder inside")
	return f
}

// changeMoments are swapMoments for any fs action.
var changeMoments = map[string]func(f *decidedFixture, swap func()){
	"before the rules":   func(f *decidedFixture, swap func()) { f.beforeRules = swap },
	"after the decision": func(f *decidedFixture, swap func()) { f.afterDecision = func() { f.afterDecision = nil; swap() } },
	"while asked": func(f *decidedFixture, swap func()) {
		f.rule("fs", f.at("a"), seam.PermissionAsk)
		f.duringAsk = func() { f.duringAsk = nil; swap() }
	},
}

// linkKinds are the links to a folder this account can make.
func linkKinds(t testing.TB) map[string]func(target, path string) error {
	kinds := map[string]func(target, path string) error{"link": makeLink}
	if runtime.GOOS == "windows" {
		if err := os.Symlink(t.TempDir(), filepath.Join(t.TempDir(), "probe")); err != nil {
			t.Logf("no folder symlinks here: %v", err)
		} else {
			kinds["symlink"] = os.Symlink
		}
	}
	return kinds
}

// The folder of the source, or of the destination, is swapped for a link into
// the denied folder, or for another folder, after the path was looked at. The
// denied folder is as it was, nothing of it is taken out, and nothing else
// changed either.
func TestChangesInFullWorkOnlyWhereTheCallWasDecided(t *testing.T) {
	swaps := map[string]func(f *decidedFixture, link func(string, string) error){
		"the folder for a link": func(f *decidedFixture, link func(string, string) error) {
			f.must(os.Rename(f.at("a"), f.at("a-aside")))
			f.must(link(f.at("other"), f.at("a")))
		},
		"the folder for another folder": func(f *decidedFixture, _ func(string, string) error) {
			f.must(os.Rename(f.at("a"), f.at("a-aside")))
			f.must(os.Rename(f.at("spare"), f.at("a")))
		},
		"the folder by fs.move": func(f *decidedFixture, link func(string, string) error) {
			for _, move := range [][2]string{{"top/a", "top/a-aside"}, {"top/f", "top/a"}} {
				if result := f.call("fs", map[string]any{"action": "move", "source": move[0], "destination": move[1]}); result.IsError {
					panic(result.Content)
				}
			}
		},
	}
	for _, action := range changes() {
		for moment, at := range changeMoments {
			for name, swap := range swaps {
				for kind, link := range linkKinds(t) {
					if kind != "link" && name != "the folder for a link" {
						continue
					}
					t.Run(strings.Join([]string{action.name, moment, name, kind}, "/"), func(t *testing.T) {
						f := changeFixture(t)
						args := action.args
						switch name {
						case "the folder for another folder":
							writeFixtureFile(t, f.at("spare/x.txt"), otherBody)
							writeFixtureFile(t, f.at("spare/d/y.txt"), otherBody)
						case "the folder by fs.move": // top/f holds a link a, which a parallel fs.move puts in place
							writeFixtureFile(t, f.at("top/a/a/x.txt"), "decided inside")
							writeFixtureFile(t, f.at("top/a/a/d/y.txt"), "decided inside")
							writeFixtureFile(t, f.at("top/f/f.txt"), "f")
							linkDir(t, f.at("other"), f.at("top/f/a"))
							args = map[string]any{}
							for key, value := range action.args {
								if path, ok := value.(string); ok && strings.HasPrefix(path, "a/") {
									value = "top/a/" + path
								}
								args[key] = value
							}
							if moment == "while asked" {
								f.rule("fs", f.at("top/a"), seam.PermissionAsk)
							}
						}
						swapped := false
						var before string
						at(f, func() {
							swapped = true
							swap(f, link)
							before = contentsOf(t, filepath.Dir(f.project))
						})
						if name == "the folder by fs.move" && moment == "while asked" {
							f.rules = f.rules[:len(f.rules)-1] // the Ask on a, which is not used
							asked := f.duringAsk
							f.duringAsk = func() { f.rules = f.rules[:len(f.rules)-1]; asked() } // the swap itself is not asked about
						}
						result := f.call("fs", args)
						if !swapped {
							t.Fatalf("nothing was swapped: %s", result.Content)
						}
						if now := contentsOf(t, filepath.Dir(f.project)); now != before {
							t.Errorf("files changed:\n%s\nwas:\n%s", now, before)
						}
						if (moment == "before the rules" || moment == "while asked") && strings.Contains(result.Content, "denies this") {
							return // the rules were asked about the swapped place, for a move again after its question, and refused it
						}
						f.requireReplaced(action.name, result)
					})
				}
			}
		}
	}
}

// The entry itself is swapped for a link into the denied folder.
func TestChangesInFullWorkOnlyOnTheDecidedEntry(t *testing.T) {
	for _, action := range changes() {
		for moment, at := range changeMoments {
			for _, key := range []string{"path", "source", "destination"} {
				path, _ := action.args[key].(string)
				if !strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "a/p/") {
					continue
				}
				for kind, link := range linkKinds(t) {
					t.Run(strings.Join([]string{action.name, moment, key, kind}, "/"), func(t *testing.T) {
						f := changeFixture(t)
						folder := strings.HasSuffix(path, "/d") || strings.HasSuffix(path, "/g")
						if !folder && !f.hasFileLinks() {
							t.Skip("no file symlinks here")
						}
						var before string
						at(f, func() {
							if err := os.Rename(f.at(path), f.at("aside")); err != nil && !os.IsNotExist(err) {
								panic(err)
							}
							if folder {
								f.must(link(f.at("other/d"), f.at(path)))
							} else {
								f.must(os.Symlink(f.at("other/x.txt"), f.at(path)))
							}
							before = contentsOf(t, filepath.Dir(f.project))
						})
						result := f.call("fs", action.args)
						if before == "" {
							t.Fatalf("nothing was swapped: %s", result.Content)
						}
						if now := contentsOf(t, filepath.Dir(f.project)); now != before {
							t.Errorf("files changed:\n%s\nwas:\n%s", now, before)
						}
						f.requireReplaced(action.name, result)
					})
				}
			}
		}
	}
}
