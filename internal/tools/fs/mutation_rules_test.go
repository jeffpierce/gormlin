package fs

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type ruledChange struct {
	name          string
	args          map[string]any
	folder, entry string // what is swapped, and what for: a link to its namesake in shut
}

func ruledChanges() []ruledChange {
	args := func(action string, rest ...any) map[string]any {
		out := map[string]any{"action": action}
		for i := 0; i < len(rest); i += 2 {
			out[rest[i].(string)] = rest[i+1]
		}
		return out
	}
	edits := []any{map[string]any{"search": "mine", "replace": "edited"}}
	return []ruledChange{
		{"create", args("write", "path", "in/n.txt", "content", "new"), "in", "in/n.txt"},
		{"create only", args("write", "path", "in/n.txt", "content", "new", "overwrite", false), "in", "in/n.txt"},
		{"create with parents", args("write", "path", "in/p/q/n.txt", "content", "new"), "in", "in/p"},
		{"overwrite", args("write", "path", "in/f.txt", "content", "new"), "in", "in/f.txt"},
		{"append", args("write", "path", "in/f.txt", "content", "new", "append", true), "in", "in/f.txt"},
		{"append new", args("write", "path", "in/n.txt", "content", "new", "append", true), "in", "in/n.txt"},
		{"edit", args("edit", "path", "in/f.txt", "edits", edits), "in", "in/f.txt"},
		{"delete", args("delete", "path", "in/f.txt"), "in", "in/f.txt"},
		{"delete folder", args("delete", "path", "in/g", "recursive", true), "in", "in/g"},
		{"move from", args("move", "source", "in/f.txt", "destination", "src/n.txt"), "in", "in/f.txt"},
		{"move to", args("move", "source", "src/s.txt", "destination", "in/n.txt"), "in", "in/n.txt"},
		{"move over", args("move", "source", "src/s.txt", "destination", "in/f.txt", "overwrite", true), "in", "in/f.txt"},
		{"move folder from", args("move", "source", "in/g", "destination", "src/g"), "in", "in/g"},
		{"move folder to", args("move", "source", "src/z", "destination", "in/z"), "in", "in/z"},
		{"copy from", args("move", "source", "in/f.txt", "destination", "src/n.txt", "copy", true), "in", "in/f.txt"},
		{"copy to", args("move", "source", "src/s.txt", "destination", "in/n.txt", "copy", true), "in", "in/n.txt"},
		{"copy over", args("move", "source", "src/s.txt", "destination", "in/f.txt", "copy", true, "overwrite", true), "in", "in/f.txt"},
	}
}

func newRuledFixture(t *testing.T) *swapFixture {
	s := newSwapFixture(t)
	for name, body := range map[string]string{"in/f.txt": "mine f", "in/g/deep.txt": "mine deep", "src/s.txt": "mine s", "src/z/z.txt": "mine z",
		"shut/f.txt": hiddenBody, "shut/n.txt": hiddenBody, "shut/s.txt": hiddenBody, "shut/g/deep.txt": hiddenBody, "shut/z/z.txt": hiddenBody, "shut/p/x.txt": hiddenBody} {
		s.write(name, body)
	}
	return s
}

// everything is each file and folder of the project but a link, and what the
// files hold, by the name each had before the swap.
func (s *swapFixture) everything() string {
	s.t.Helper()
	var all []string
	err := filepath.WalkDir(s.p, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return err
		}
		body, _ := os.ReadFile(path)
		all = append(all, strings.Replace(strings.TrimPrefix(path, s.p), "-aside", "", 1)+" "+string(body))
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
	// The walk is in the order of the names of now.
	for i := range all {
		for j := i; j > 0 && all[j] < all[j-1]; j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	return strings.Join(all, "\n")
}

// toggle swaps what is at name for a link to its namesake in the denied
// folder, or puts it back. On Windows a file in use cannot be swapped.
func (s *swapFixture) toggle(name string, link func(target, path string) error) bool {
	path, aside := s.at(name), s.at(name+"-aside")
	target := s.at("shut")
	if name != "in" {
		target = s.at("shut" + strings.TrimPrefix(name, "in"))
	}
	info, err := os.Lstat(path)
	switch {
	case err == nil && tools.LeadsElsewhere(info):
		s.check(os.Remove(path))
		if err := os.Rename(aside, path); err != nil && !os.IsNotExist(err) {
			s.check(link(target, path))
			return false
		}
		return true
	case err == nil:
		if err := os.Rename(path, aside); err != nil {
			if runtime.GOOS != "windows" {
				panic(err)
			}
			return false
		}
	}
	s.check(link(target, path))
	return true
}

func (s *swapFixture) requireShut(before, when string) {
	s.t.Helper()
	for _, line := range strings.Split(s.everything(), "\n") {
		if strings.Contains(line, hiddenBody) && !strings.HasPrefix(line, string(filepath.Separator)+"shut") {
			s.t.Errorf("%s: denied text was taken out: %s", when, line)
		}
	}
	if now := s.shut(); now != before {
		s.t.Errorf("%s: the denied folder changed:\n%s\nwas:\n%s", when, now, before)
	}
}

func (s *swapFixture) shut() string {
	return (&folderSwap{t: s.t, outside: s.at("shut")}).outsideNow()
}

// The folder a change works in, and the entry itself, are swapped at every step
// of it in turn, and back and again: the denied folder stays as it was, and a
// change that fails changed nothing anywhere.
func TestRuledChangesStayWhereTheyWereDecided(t *testing.T) {
	moments := map[string][]string{"checked": {"checked"}, "staged": {"staged"}, "rechecked": {"rechecked"}, "judged": {"judged"}, "published": {"published"},
		"back and again": {"checked", "staged", "rechecked", "judged", "published"}, "decided and back": {"decided", "checked"},
		"decided, back and again": {"decided", "checked", "rechecked"}, "back before the end": {"checked", "judged"}}
	kinds := map[string]func(target, path string) error{"symlink": os.Symlink}
	if runtime.GOOS == "windows" {
		kinds["junction"] = nil // made below
	}
	for _, change := range ruledChanges() {
		for moment, steps := range moments {
			for _, swapped := range []string{change.folder, change.entry} {
				for kind, link := range kinds {
					t.Run(strings.Join([]string{change.name, swapped, moment, kind}, "/"), func(t *testing.T) {
						s := newRuledFixture(t)
						if kind == "symlink" {
							s.needFileLinks()
						} else {
							link = func(target, path string) error {
								s.link(strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(target, s.p)), "/"), strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(path, s.p)), "/"))
								return nil
							}
							if strings.HasSuffix(swapped, ".txt") {
								t.Skip("a junction leads to a folder")
							}
						}
						before, shut := s.everything(), s.shut()
						swap := func(step string) {
							for _, at := range steps {
								if at == step {
									s.toggle(swapped, link)
								}
							}
						}
						s.decided = func() { swap("decided") }
						testHookMutation = swap
						t.Cleanup(func() { testHookMutation = nil })
						result := s.call(seam.PermissionTierFull, change.args)
						testHookMutation = nil
						s.requireShut(shut, "afterwards")
						if strings.Contains(result.Content, sha256Hex([]byte(hiddenBody))) {
							t.Errorf("the denied file's hash came back: %s", result.Content)
						}
						if result.IsError {
							if now := s.everything(); now != before {
								t.Errorf("it failed (%s) and changed\n%s\ninto\n%s", result.Content, before, now)
							}
						}
					})
				}
			}
		}
	}
}

// swappingRules swaps around the evaluation of a rule, the closest a swap can
// come to it.
type swappingRules struct {
	*toolperm.Authority
	around func(evaluate func())
}

func (r *swappingRules) Evaluate(req toolperm.Request) (verdict toolperm.Verdict) {
	evaluate := func() { verdict = r.Authority.Evaluate(req) }
	if r.around == nil {
		evaluate()
	} else {
		r.around(evaluate)
	}
	return verdict
}

// The check of what is in a folder looks at the folder that goes, whatever its
// name leads to while the rules are asked, once or at every question. The rule
// names the protected file directly, through a link, or by its other name.
func TestInsideCheckLooksAtTheFolderThatGoes(t *testing.T) {
	for _, action := range []string{"delete", "move"} {
		for _, rule := range []string{"in/g/kept.txt", "way/g/kept.txt", "src/kept.txt"} {
			for _, when := range []string{"once", "at every question", "back at the next"} {
				t.Run(strings.Join([]string{action, rule, when}, "/"), func(t *testing.T) {
					s := newRuledFixture(t)
					s.write("in/g/kept.txt", "kept")
					s.write("free/g/deep.txt", "free")
					s.link("in", "way")
					s.check(os.Link(s.at("in/g/kept.txt"), s.at("src/kept.txt")))
					s.rule("fs."+action, rule, seam.PermissionDeny)
					rules := &swappingRules{Authority: s.authority}
					s.registry.SetPermissions(rules, nil)
					away := false
					toggle := func() {
						if !away {
							if err := os.Rename(s.at("in"), s.at("in-aside")); err != nil && runtime.GOOS == "windows" {
								return // in use, so it cannot be swapped now
							}
							s.link("free", "in")
							away = true
						} else {
							s.check(os.Remove(s.at("in")))
							s.rename("in-aside", "in")
							away = false
						}
					}
					asked := 0
					testHookMutation = func(step string) {
						if step == map[string]string{"delete": "rechecked", "move": "checked"}[action] {
							testHookMutation = nil
							rules.around = func(evaluate func()) {
								asked++
								if when == "once" && asked == 1 || when != "once" {
									toggle()
								}
								evaluate()
								if when == "at every question" {
									toggle()
								}
							}
						}
					}
					t.Cleanup(func() { testHookMutation = nil })
					args := map[string]any{"action": "delete", "path": "in/g", "recursive": true}
					if action == "move" {
						args = map[string]any{"action": "move", "source": "in/g", "destination": "src/g"}
					}
					result := s.call(seam.PermissionTierFull, args)
					if asked == 0 {
						t.Fatalf("no rule was asked: %s", result.Content)
					}
					if away {
						toggle()
					}
					if !result.IsError {
						t.Errorf("it went: %s", result.Content)
					}
					for _, name := range []string{"in/g/kept.txt", "in/g/deep.txt"} {
						if _, err := os.Stat(s.at(name)); err != nil {
							t.Errorf("%v: %s", err, result.Content)
						}
					}
				})
			}
		}
	}
}
