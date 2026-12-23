package pathid

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Every link on the way is found where it lies: through folders, relative and
// by another link, up to a name that is missing, a dead end or a loop.
func TestPassedLinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(path string) string { return filepath.Join(base, filepath.FromSlash(path)) }
	if err := errors.Join(os.MkdirAll(at("real/deep/private"), 0o700), os.MkdirAll(at("ways"), 0o700)); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, at("real"), at("ways/abs"))
	mustSymlink(t, filepath.Join("ways", "abs"), at("rel"))
	mustSymlink(t, filepath.Join("..", "..", "rel", "deep"), at("real/deep/up"))
	mustSymlink(t, at("nothing"), at("dead"))
	mustSymlink(t, at("loop"), at("loop"))
	for path, want := range map[string][]string{
		"real/deep":                     {},
		"ways/abs/deep":                 {"ways/abs"},
		"rel":                           {"rel", "ways/abs"},
		"rel/deep/missing/more":         {"rel", "ways/abs"},
		"ways/abs/deep/up/private":      {"ways/abs", "real/deep/up", "rel", "ways/abs"},
		"dead/private":                  {"dead"},
		"ways/../ways/abs/deep/../deep": {"ways/abs"},
	} {
		passed := PassedLinks(at(path))
		if len(passed) != len(want) {
			t.Errorf("%s: %v, want %v", path, passed, want)
			continue
		}
		for i, link := range passed {
			if info, err := os.Lstat(at(want[i])); link.Path != at(want[i]) || err != nil || !os.SameFile(info, link.Info) {
				t.Errorf("%s: link %d is %s, want %s (%v)", path, i, link.Path, want[i], err)
			}
		}
	}
	if passed := PassedLinks(at("loop/x")); len(passed) == 0 || len(passed) > 64 {
		t.Errorf("a loop gives %d links", len(passed))
	}
}
