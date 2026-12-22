package codex

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Codex gets the shared git folder of a linked worktree the way Gormlin's own
// commands do: read only, with the protected places inside it still refused.
func TestProjectProfileReadsALinkedWorktreesGitFolder(t *testing.T) {
	scratchGitHome(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, tree := filepath.Join(base, "main"), filepath.Join(base, "tree")
	for _, args := range [][]string{{"init", "-q", main},
		{"-C", main, "-c", "user.name=T", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "one"},
		{"-C", main, "worktree", "add", "-q", "-b", "side", tree}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	common := filepath.Join(main, ".git")
	secret := filepath.Join(common, "keys")
	request := func(root string) seam.DispatchRequest {
		boundary, err := credentialpaths.ProjectBoundary(root, nil, "agent:test",
			credentialpaths.Sources{EnrolledFiles: func() ([]string, error) { return []string{secret}, nil }})
		if err != nil {
			t.Fatal(err)
		}
		return seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}
	}
	req := request(tree)
	policy, failure := projectThreadPolicyFor(req, projectVersionTransport{version: "0.174.0"}, nil)
	if failure != nil {
		t.Fatal(failure)
	}
	filesystem := policy.config["permissions"].(map[string]any)[policy.id].(map[string]any)["filesystem"].(map[string]any)
	if filesystem[common] != "read" || filesystem[main] != nil || filesystem[secret] != "deny" || filesystem[":root"] != "deny" || filesystem[":workspace_roots"] != nil {
		t.Errorf("unexpected filesystem profile: %v", filesystem)
	}
	if got := provider.HostContextInstructions(req); !strings.Contains(got, "linked git worktree") || !strings.Contains(got, "needs Full mode") {
		t.Errorf("Codex is not told that commits need Full mode: %q", got)
	}
	if got := provider.HostContextInstructions(request(main)); strings.Contains(got, "linked git worktree") {
		t.Errorf("an ordinary repository got the worktree note: %q", got)
	}
}
