//go:build windows

package dag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"golang.org/x/sys/windows"
)

func TestGitPartialRemovalIsRecoveredAfterWindowsFileUnlock(t *testing.T) {
	f := newCleanupFixture(t, "locked-file-run", "failed", "active")
	locked := filepath.Join(f.worktree.Path, "locked.txt")
	cleanupWrite(t, locked, "held open")
	cleanupGit(t, f.worktree.Path, "add", "--", "locked.txt")
	cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "lock target")
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(locked), windows.GENERIC_READ, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = windows.CloseHandle(h)
		}
	}()
	if err := f.store.cleanupTerminalRun(context.Background(), "locked-file-run"); err != nil {
		t.Fatal(err)
	}
	if _, registered, err := gitworktree.RegistrationAt(context.Background(), nil, f.repo, f.worktree.Path); err != nil {
		t.Fatal(err)
	} else if registered {
		t.Fatal("locked Git removal did not reproduce the partial unregistration")
	}
	if !f.hasPath() {
		t.Fatal("locked file did not leave the residual folder")
	}
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	closed = true
	if err := f.store.cleanupTerminalRun(context.Background(), "locked-file-run"); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		run, readErr := f.store.copyRun("locked-file-run")
		if readErr != nil {
			t.Fatal(readErr)
		}
		t.Fatalf("next sweep did not remove unlocked residual: state=%s error=%s logs=%s", run.Tasks[0].Attempts[0].Worktree.State, run.Tasks[0].Attempts[0].Worktree.Error, f.logText.String())
	}
	list := cleanupCommand(t, f.repo, "worktree", "list", "--porcelain")
	if strings.Contains(list, "worktree "+f.worktree.Path+"\n") {
		t.Fatal("residual still appears registered")
	}
	if _, err := os.Stat(f.worktree.Path); !os.IsNotExist(err) {
		t.Fatalf("path stat after recovery: %v", err)
	}
}
