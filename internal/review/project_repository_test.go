package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// A changeset's before images come from Git history, so a .git file in the
// project cannot make them another repository's; a linked worktree's can be.
func TestProjectReviewCaptureReadsOnlyTheProjectsHistory(t *testing.T) {
	base := t.TempDir()
	outside, linked, project := filepath.Join(base, "outside"), filepath.Join(base, "linked"), filepath.Join(base, "project")
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", outside, "-c", "user.name=T", "-c", "user.email=t@example.invalid"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{outside, project} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write(filepath.Join(outside, "notes.txt"), "OUTSIDE")
	git("add", "notes.txt")
	git("commit", "-qm", "c")
	git("worktree", "add", "-q", "--detach", linked)
	write(filepath.Join(project, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(outside, ".git"))+"\n")
	for _, dir := range []string{linked, project} {
		write(filepath.Join(dir, "notes.txt"), "changed")
	}
	capture := func(root string, bounded bool) (string, error) {
		ctx := context.Background()
		if bounded {
			ctx = tools.WithReadBoundary(ctx, tools.NewReadBoundary([]string{root}, nil, tools.CredentialSources{}))
		}
		snapshot, err := Capture(ctx, root, []string{"notes.txt"})
		if err != nil {
			return "", err
		}
		return string(snapshot.Files[0].Before.Content), nil
	}
	if before, err := capture(project, true); err == nil || !strings.Contains(err.Error(), tools.CodeToolTierDenied) || !strings.Contains(err.Error(), tools.ReadPathGitOutside) {
		t.Fatalf("captured another repository's file: %q, %v", before, err)
	}
	for name, root := range map[string]string{"linked worktree": linked, "full access": project} {
		if before, err := capture(root, root == linked); err != nil || before != "OUTSIDE" {
			t.Fatalf("%s: %q, %v", name, before, err)
		}
	}
}
