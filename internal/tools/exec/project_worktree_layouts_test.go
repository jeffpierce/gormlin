package exec

import (
	"context"
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Other layouts whose .git is a file, and the spellings git may have used.
func TestProjectGitFileLayouts(t *testing.T) {
	w := newWorktreeWorld(t)
	t.Run("submodule", func(t *testing.T) {
		super := filepath.Join(w.base, "super")
		newRepository(t, super)
		hostGit(t, super, "submodule", "--quiet", "add", w.other, "part")
		w.takeLogs()
		w.fails(t, filepath.Join(super, "part"), "status")
		if logged := w.takeLogs(); !strings.Contains(logged, "cause=gitdir_is_not_a_linked_worktree") {
			t.Errorf("refusal not logged: %s", logged)
		}
		w.works(t, super, "", "status", "--short")
	})
	t.Run("separate git folder", func(t *testing.T) {
		apart := filepath.Join(w.base, "apart")
		if err := os.Mkdir(apart, 0o755); err != nil {
			t.Fatal(err)
		}
		hostGit(t, apart, "init", "-q", "--separate-git-dir", filepath.Join(w.base, "apart-git"), ".")
		w.takeLogs()
		w.fails(t, apart, "status")
		w.reads(t, false, apart, filepath.Join(w.base, "apart-git", "HEAD"))
		if logged := w.takeLogs(); !strings.Contains(logged, "cause=gitdir_is_not_a_linked_worktree") {
			t.Errorf("refusal not logged: %s", logged)
		}
	})
	t.Run("relative pointers", func(t *testing.T) {
		writeText(t, filepath.Join(w.tree, ".git"), "gitdir: ../main/.git/worktrees/tree\n")
		writeText(t, filepath.Join(w.main, ".git", "worktrees", "tree", "gitdir"), "../../../../tree/.git\n")
		w.history(t, w.tree)
	})
	t.Run("bare repository", func(t *testing.T) {
		bare := filepath.Join(w.base, "bare")
		hostGit(t, w.base, "clone", "-q", "--bare", w.main, bare)
		hostGit(t, bare, "worktree", "add", "-q", "-b", "work", filepath.Join(bare, "work"))
		w.history(t, filepath.Join(bare, "work"))
		w.fails(t, filepath.Join(bare, "work"), "config", "--file", filepath.Join(bare, "config"), "core.pager", "made")
	})
	t.Run("protected location", func(t *testing.T) {
		secret := filepath.Join(w.other, ".git", "keys", "id")
		writeText(t, secret, "fixture-credential")
		w.denied = []string{filepath.Dir(secret)}
		w.history(t, w.otherTree)
		w.reads(t, false, w.otherTree, secret)
		w.denied = []string{w.other}
		w.takeLogs()
		w.fails(t, w.otherTree, "status")
		w.reads(t, false, w.otherTree, filepath.Join(w.other, ".git", "HEAD"))
		if logged := w.takeLogs(); !strings.Contains(logged, "cause=common_folder_in_a_protected_location") {
			t.Errorf("refusal not logged: %s", logged)
		}
		w.denied = nil
	})
	t.Run("through a link", func(t *testing.T) {
		link := filepath.Join(w.base, "link")
		if runtime.GOOS == "windows" {
			if out, err := osexec.Command("cmd", "/c", "mklink", "/J", link, w.other).CombinedOutput(); err != nil {
				t.Fatalf("mklink: %v %s", err, out)
			}
		} else if err := os.Symlink(w.other, link); err != nil {
			t.Fatal(err)
		}
		writeText(t, filepath.Join(w.otherTree, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(link, ".git", "worktrees", "other-tree"))+"\n")
		w.history(t, w.otherTree)
	})
}

type startedJobs struct{ seam.CommandJobs }

func (startedJobs) Start(context.Context, seam.JobStartIntent, seam.JobProcessSpec) (seam.JobAdmission, error) {
	return seam.JobAdmission{Job: seam.JobRecord{State: seam.JobRunning}}, nil
}

// The advice reaches the agent in the result of the exec tool, and only when
// the shared git folder refused the write.
func TestSharedGitNoticeReachesTheAgent(t *testing.T) {
	const folder = "/work/main/.git"
	for stderr, want := range map[string]bool{
		"fatal: Unable to create '/work/main/.git/worktrees/tree/index.lock': Read-only file system\n": true,
		"fatal: Unable to create '/work/tree/made.lock': Read-only file system\n":                      false,
		"fatal: ambiguous argument 'x' in /work/main/.git\n":                                           false,
	} {
		service := retainedCommand(t, func(capture seam.JobOutputCapture) { capture.Offer(seam.JobStderr, []byte(stderr)) })
		encoded, err := runForeground(fullTierContext(), service, service, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{ID: "call-1"},
			Params{Command: "git"}, Prepared{sharedGit: folder}, &memoryRetainer{})
		if err != nil {
			t.Fatal(err)
		}
		var result ForegroundResult
		if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(result.Notice, sharedGitAdvice); got != want {
			t.Errorf("%q: notice %q, want advice=%v", stderr, result.Notice, want)
		}
	}
	for shared, want := range map[string]string{folder: sharedGitAdvice, "": ""} {
		encoded, err := startBackground(context.Background(), startedJobs{}, seam.JobProducer{}, Params{}, Prepared{sharedGit: shared})
		if err != nil {
			t.Fatal(err)
		}
		var result BackgroundResult
		if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil || result.Notice != want {
			t.Errorf("background notice %q, want %q (%v)", result.Notice, want, err)
		}
	}
}
