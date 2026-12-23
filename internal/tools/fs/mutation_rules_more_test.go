package fs

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// approving has the operator say yes to every delete outside the project.
func (s *swapFixture) approving(during func()) {
	s.registry.RegisterRich(FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		ctx = tools.WithExactApproval(ctx, func(ctx context.Context, _ toolperm.ExactEffect, recheck func(context.Context) error) error {
			during()
			return recheck(ctx)
		})
		return Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: s.p, Source: "test"}), nil, call.Arguments)
	})
}

// A delete outside the project removes what the operator was shown. A folder in
// it is swapped for a link beside it, which an os.Root would follow.
func TestRuledDeleteOutsideTheProject(t *testing.T) {
	for _, step := range []string{"", "approval", "rechecked", "judged"} {
		t.Run(step, func(t *testing.T) {
			s := newRuledFixture(t)
			s.write("../out/w/sub/a.txt", "a")
			s.write("../out/w/sub/b/c.txt", "c")
			s.write("../out/kept/a.txt", hiddenBody)
			s.write("../out/kept/b/c.txt", hiddenBody)
			s.rule("fs", "../out/kept", seam.PermissionDeny)
			swap := func() {
				if runtime.GOOS != "windows" {
					s.rename("../out/w/sub", "../out/sub-aside")
					s.linkRelative("../kept", "../out/w/sub")
				} else {
					s.rename("../out/w/sub", "../out/sub-aside")
					s.link("../out/kept", "../out/w/sub")
				}
			}
			s.approving(func() {
				if step == "approval" {
					swap()
				}
			})
			testHookMutation = func(at string) {
				if at == step {
					swap()
				}
			}
			t.Cleanup(func() { testHookMutation = nil })
			result := s.call(seam.PermissionTierFull, map[string]any{"action": "delete", "path": s.at("../out/w"), "recursive": true})
			if body, err := os.ReadFile(s.at("../out/kept/b/c.txt")); err != nil || string(body) != hiddenBody {
				t.Fatalf("the protected file: %q %v", body, err)
			}
			_, err := os.Lstat(s.at("../out/w"))
			if (step == "") != os.IsNotExist(err) || (step == "") == result.IsError {
				t.Errorf("%v: %s", err, result.Content)
			}
		})
	}
}

// A link that leads into a denied folder, or away from one, is moved and deleted
// as itself.
func TestRuledChangesOfALinkItself(t *testing.T) {
	for _, args := range []map[string]any{{"action": "delete", "path": "x/way"}, {"action": "move", "source": "x/way", "destination": "src/way"}} {
		s := newRuledFixture(t)
		s.link("in", "x/way")
		if result := s.call(seam.PermissionTierFull, args); result.IsError {
			t.Errorf("%v: %s", args, result.Content)
		}
		if _, err := os.Lstat(s.at("x/way")); !os.IsNotExist(err) {
			t.Errorf("%v: %v", args, err)
		}
		if body, err := os.ReadFile(s.at("in/f.txt")); err != nil || string(body) != "mine f" {
			t.Errorf("%v: %q %v", args, body, err)
		}
	}
}

// Windows drops dots and spaces at the end of a name and minds no letter case:
// the rules see the name that is used, and that name is used.
func TestRuledChangesUseTheNameTheSystemUses(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows names")
	}
	s := newRuledFixture(t)
	s.rule("fs", "in/later.txt", seam.PermissionDeny)
	for _, name := range []string{"in/later.txt", "in/later.txt.", "in/later.txt "} {
		if result := s.call(seam.PermissionTierFull, map[string]any{"action": "write", "path": name, "content": "new"}); !result.IsError {
			t.Errorf("%q: %s", name, result.Content)
		}
	}
	for name, want := range map[string]string{"in/n.txt.": "in/n.txt", "IN/F.TXT": "in/f.txt", `in\g\DEEP.txt`: "in/g/deep.txt", "in/p./q./n.txt": "in/p/q/n.txt"} {
		if result := s.call(seam.PermissionTierFull, map[string]any{"action": "write", "path": name, "content": "new"}); result.IsError {
			t.Errorf("%q: %s", name, result.Content)
		}
		if found, err := os.ReadDir(filepath.Dir(s.at(want))); err != nil || !strings.Contains(namesOf(found), "|"+filepath.Base(want)+"|") {
			t.Errorf("%q: %s %v", name, namesOf(found), err)
		}
	}
	if result := s.call(seam.PermissionTierFull, map[string]any{"action": "delete", "path": "IN/F.TXT"}); result.IsError {
		t.Error(result.Content)
	}
	if result := s.call(seam.PermissionTierFull, map[string]any{"action": "move", "source": "IN/G", "destination": "src/G2"}); result.IsError {
		t.Error(result.Content)
	}
}

func namesOf(entries []os.DirEntry) string {
	names := "|"
	for _, entry := range entries {
		names += entry.Name() + "|"
	}
	return names
}

// In Full a file is moved and deleted without the right to read it, and a folder
// is written in below one that cannot be listed.
func TestRuledChangesNeedNoRightToRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("Unix permissions")
	}
	s := newRuledFixture(t)
	s.check(os.Chmod(s.at("in/f.txt"), 0))
	s.write("top/w/f.txt", "f")
	s.check(os.Chmod(s.at("top"), 0o311))
	s.check(os.Mkdir(s.at("in/locked"), 0))
	t.Cleanup(func() { _ = os.Chmod(s.at("top"), 0o755) })
	for _, args := range []map[string]any{
		{"action": "move", "source": "in/f.txt", "destination": "src/f.txt"},
		{"action": "move", "source": "src/f.txt", "destination": "src/s.txt", "overwrite": true},
		{"action": "delete", "path": "src/s.txt"},
		{"action": "write", "path": "top/w/f.txt", "content": "new"},
		{"action": "delete", "path": "in/locked", "recursive": true},
	} {
		if result := s.call(seam.PermissionTierFull, args); result.IsError {
			t.Errorf("%v: %s", args, result.Content)
		}
	}
}

// A rule made after the call was decided holds it from when it opens its folder.
func TestRuleMadeSinceTheDecision(t *testing.T) {
	for _, change := range ruledChanges() {
		s := newRuledFixture(t)
		s.rules = nil
		s.decided = func() { s.rule("fs", "in", seam.PermissionDeny) }
		before := s.everything()
		if result := s.call(seam.PermissionTierFull, change.args); !result.IsError || !strings.Contains(result.Content, "do not allow") || s.everything() != before {
			t.Errorf("%s: %s", change.name, result.Content)
		}
	}
}
