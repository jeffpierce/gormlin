package gitworktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These fixtures use only local temporary directories and local Git commands;
// transport and prompts are disabled, and no remote or account is contacted.
func TestInspectDistinguishesDiscoveryFailure(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if _, found, err := Inspect(context.Background(), nil, dir); err != nil || found {
		t.Fatalf("ordinary non-repository: found=%v error=%v", found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("broken gitdir"), 0600); err != nil {
		t.Fatal(err)
	}
	_, found, err := Inspect(context.Background(), nil, dir)
	var typed seam.TypedError
	if found || err == nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "repository_discovery" {
		t.Fatalf("broken marker must remain unknown: found=%v error=%v", found, err)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("underlying Git exit was lost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, found, err = Inspect(ctx, nil, dir)
	if found || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation became a non-repository: found=%v error=%v", found, err)
	}
	t.Setenv("PATH", t.TempDir())
	_, found, err = Inspect(context.Background(), nil, dir)
	if found || err == nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "repository_discovery" {
		t.Fatalf("missing Git became a non-repository: found=%v error=%v", found, err)
	}
}

func TestNotRepositoryRequiresExactDiagnostic(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="}
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Skipf("could not obtain local Git exit: %v", err)
	}
	e := &commandError{verb: "rev-parse", cause: exit, stderr: "fatal: not a git repository (or any of the parent directories): .git"}
	if !notRepository(e) {
		t.Fatal("exact non-repository result was not recognized")
	}
	e.stderr = "fatal: detected dubious ownership in repository"
	if notRepository(e) {
		t.Fatal("different exit-128 cause was misclassified")
	}
}
