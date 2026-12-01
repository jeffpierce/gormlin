package gitworktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRegistrationAndOwnershipAcceptWindowsShortAlias(t *testing.T) {
	// A name longer than the 8.3 limits with spaces forces an alias when
	// enabled. On CI an ancestor (such as RUNNER~1) can supply it instead.
	root := filepath.Join(t.TempDir(), "Worktree registration alias fixture")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	long, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	in, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("get short spelling for test directory: length=%d, err=%v", n, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("the fixture directory and all ancestors have no distinct 8.3 spelling on this volume")
	}
	shortInfo, err := os.Stat(short)
	if err != nil || !os.SameFile(info, shortInfo) {
		t.Fatalf("expected both spellings to name the test directory: %v", err)
	}

	repo := filepath.Join(long, "repo")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main", repo)
	git("-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath="+filepath.Join(repo, ".git", "test-hooks"),
		"commit", "-q", "--allow-empty", "-m", "base")
	shortCheckout := filepath.Join(short, "linked")
	longCheckout := filepath.Join(long, "linked")
	git("-C", repo, "worktree", "add", "-q", "-b", "alias-test", shortCheckout)

	ctx, logger := context.Background(), quietLog()
	for _, path := range []string{shortCheckout, longCheckout} {
		row, found, err := RegistrationAt(ctx, logger, repo, path)
		if err != nil || !found || row.Branch != "alias-test" {
			t.Errorf("registration for %q: row=%+v, found=%v, err=%v", path, row, found, err)
		}
		owned, reason, err := OwnsLinkedCheckout(ctx, logger, repo, path)
		if err != nil || !owned {
			t.Errorf("ownership for %q: owned=%v, reason=%q, err=%v", path, owned, reason, err)
		}
	}
}
