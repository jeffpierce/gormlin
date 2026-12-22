package toolperm_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// A rule names a folder by the spelling the operator saved; a call's path is
// resolved (links followed). Both must name the same folder, so a rule saved
// through a link still asks for a read inside it.
func TestRuleSavedThroughALinkStillMatchesTheResolvedCall(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real-notes")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "notes")
	if err := os.Symlink(real, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks need a privilege here: %v", err)
		}
		t.Fatal(err)
	}
	resolvedFile, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	call := toolperm.Request{Subjects: toolperm.SubjectChain("fs", "read", "", ""), Scopes: []string{"path:" + filepath.Join(resolvedFile, "a.txt")}}
	for _, level := range []seam.PermissionLevel{seam.PermissionAsk, seam.PermissionDeny} {
		h := newHarness(t, seam.PermissionRule{Subject: "fs.read", Agent: "*", Scope: "path:" + link, Level: level})
		perms, err := toolperm.New(toolperm.Deps{Security: h.cfg.read, Questions: h.questions, Config: h.cfg})
		if err != nil {
			t.Fatal(err)
		}
		verdict := perms.Evaluate(call)
		want := toolperm.Ask
		if level == seam.PermissionDeny {
			want = toolperm.Deny
		}
		if verdict.Outcome != want {
			t.Errorf("rule %s on %s: outcome %s for a read inside it, want %s", level, link, verdict.Outcome, want)
		}
	}
}

// On a volume that ignores case, a rule saved in another case is the same
// folder. Skipped where the file system tells the two spellings apart.
func TestRuleInAnotherCaseMatchesWhereTheVolumeIgnoresCase(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "Notes")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "NOTES")
	if _, err := os.Stat(other); err != nil {
		t.Skip("this volume tells cases apart")
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, seam.PermissionRule{Subject: "fs.read", Agent: "*", Scope: "path:" + strings.ToLower(other), Level: seam.PermissionAsk})
	perms, err := toolperm.New(toolperm.Deps{Security: h.cfg.read, Questions: h.questions, Config: h.cfg})
	if err != nil {
		t.Fatal(err)
	}
	verdict := perms.Evaluate(toolperm.Request{Subjects: toolperm.SubjectChain("fs", "read", "", ""), Scopes: []string{"path:" + filepath.Join(resolved, "a.txt")}})
	if verdict.Outcome != toolperm.Ask {
		t.Fatalf("rule in another case: outcome %s, want ask", verdict.Outcome)
	}
}
