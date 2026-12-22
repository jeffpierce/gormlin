package codex

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn is refused when a file that is closed since the last one has another
// name a command could read. Ordinary hard links do not matter.
func TestProjectProfileRefusesProtectedFilesWithOtherNames(t *testing.T) {
	scratchGitHome(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, added := filepath.Join(base, "app"), filepath.Join(base, "added")
	place := filepath.Join(root, "s", "k")
	for path, name := range map[string]string{place: filepath.Join(added, "alias"), filepath.Join(base, "store", "a.js"): filepath.Join(root, "a.js")} {
		for _, dir := range []string{filepath.Dir(path), filepath.Dir(name)} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(path, []byte("fixture-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(path, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, denied := range []string{place, filepath.Dir(place), filepath.Join(root, "other")} {
		boundary := &seam.ProjectReadBoundary{Root: root, Added: []string{added}, Denied: []seam.ProjectDeniedPath{{Path: denied, Class: seam.ProjectDeniedByRule}}}
		_, failure := projectThreadPolicyFor(seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.179.0", ended: make(chan struct{})}, nil)
		if filepath.Base(denied) == "other" {
			if failure != nil {
				t.Errorf("ordinary hard links: %v", failure)
			}
			continue
		}
		if failure == nil || failure.UnderlyingCause.Type != "protected_file_has_other_name" {
			t.Errorf("%s: %v", denied, failure)
			continue
		}
		t.Log(failure.Message)
	}
}

// The same with a real Codex: what was linked before the rule stays
// readable in its sandbox, which is why the next turn must not start.
func TestRealCodexReadsAHardLinkMadeBeforeProtection(t *testing.T) {
	codex, home := codexInScratchHome(t)
	root := filepath.Join(home, "work", "app")
	place := filepath.Join(root, "s", "k")
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte("not yet"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Codex's sandbox there makes no hard links, so another program does.
		if err := os.Link(place, filepath.Join(root, "alias")); err != nil {
			t.Fatal(err)
		}
	} else {
		codex.run(t, codex.thread(t, codex.policy(t, root, credentialpaths.Sources{})), "ln s/k alias")
	}
	if err := os.WriteFile(place, []byte("fixture-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	rule := seam.PermissionRule{Agent: "*", Subject: "fs.read", Scope: "path:" + place, Level: seam.PermissionDeny}
	boundary, err := credentialpaths.ProjectBoundary(root, []seam.PermissionRule{rule}, "agent:test", credentialpaths.Sources{})
	if err != nil {
		t.Fatal(err)
	}
	files, err := codex.conn.LaunchedFiles()
	if err != nil {
		t.Fatal(err)
	}
	policy, failure := projectThreadPolicyFor(seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.179.0", files: files, ended: codex.ended}, nil)
	if failure == nil {
		out := codex.run(t, codex.thread(t, policy), "cat s/k", "cat alias")
		t.Fatalf("the turn started; it read the file by its other name: %t", strings.Contains(out[1], "fixture-secret"))
	}
	if failure.UnderlyingCause.Type != "protected_file_has_other_name" {
		t.Fatal(failure)
	}
}
