//go:build windows

package exec

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The shell of an older Git for Windows cannot start in the sandbox. The agent
// is told so whenever that is what happened, whatever was printed, and never
// for a failure of git's own.
func TestProjectWindowsExplainsGitsShell(t *testing.T) {
	w := newProjectWorld(t)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(w.base, "gitconfig"))
	w.file(t, filepath.Join(w.base, "gitconfig"), "[user]\n\tname = Test\n\temail = test@example.test\n")
	git, err := osexec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bash := filepath.Join(filepath.Dir(git), "..", "usr", "bin", "bash.exe")
	if filepath.Base(filepath.Dir(git)) != "cmd" {
		bash = filepath.Join(filepath.Dir(git), "..", "..", "usr", "bin", "bash.exe")
	}
	advice, version, err := sandbox.GitShellNotice(bash)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Git for Windows %s: %q", version, advice)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, log)
	authority, err := jobcontrol.New(jobcontrol.Options{Store: store, Sources: testJobSources{}, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log),
		Launcher: jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(w.logs, nil))), Owner: seam.HostProcessIdentity{MachineID: "m", PID: 1, CreationToken: "t"}, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close(context.Background())
	producer := seam.JobProducer{PrincipalID: "p", HostID: "h", Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: "o", ToolCallID: "tc", ConfigRevision: seam.ConfigRevisionString("1")}
	exit := func(p Params) seam.JobProcessExit {
		t.Helper()
		prepared, err := w.tool.Prepare(w.ctx(t), p)
		if err != nil {
			t.Fatal(err)
		}
		admitted, err := startBackground(w.ctx(t), authority, producer, p, prepared)
		if err != nil {
			t.Fatal(err)
		}
		var receipt BackgroundResult
		if err := json.Unmarshal([]byte(admitted.Content), &receipt); err != nil {
			t.Fatal(err)
		}
		job := waitDrainTerminal(t, authority, seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{EndpointID: "e", PrincipalID: "p", HostID: "h"}}, seam.JobTarget{JobID: receipt.JobID, JobAttemptID: receipt.JobAttemptID}, time.Minute)
		if job.Exit == nil || job.Exit.RootExitCode == nil {
			t.Fatalf("%v: no exit: %+v", p, job)
		}
		return *job.Exit
	}
	run := func(want bool, p Params) {
		t.Helper()
		got := exit(p)
		t.Logf("%s %v -> exit %d, notice %q", p.Command, p.Args, *got.RootExitCode, got.Notice)
		if explained := strings.Contains(got.Notice, "Git for Windows "+version) && strings.Contains(got.Notice, "Full mode"); explained != (want && advice != "") || !want && got.Notice != "" {
			t.Errorf("%s %v: explained=%v, want %v", p.Command, p.Args, explained, want)
		}
		// The foreground result an agent reads carries the same words.
		result := compactForeground(seam.JobRecord{}, seam.JobForegroundResult{Status: seam.JobStatus{Job: seam.JobRecord{State: seam.JobTerminal, Exit: &got}}})
		if result.Notice != got.Notice {
			t.Errorf("the agent reads %q", result.Notice)
		}
	}
	run(false, Params{Command: "git", Args: []string{"init", "-q", "."}})
	run(false, Params{Command: "git", Args: []string{"add", "file.txt"}})
	run(false, Params{Command: "git", Args: []string{"commit", "-q", "-m", "first"}})
	run(false, Params{Command: "git", Args: []string{"commit", "-m", "nothing to commit"}}) // exit 1, as with a failing hook
	run(false, Params{Command: "git", Args: []string{"log", "no-such-branch"}})
	run(false, Params{Command: "git", Args: []string{"commit", "--no-such-option"}})

	w.file(t, filepath.Join(w.project, ".git", "hooks", "pre-commit"), "#!/bin/sh\necho the hook refuses\nexit 1\n")
	commit := []string{"commit", "--allow-empty", "-m", "second"}
	run(true, Params{Command: "git", Args: commit})
	run(true, Params{Command: "cmd.exe", Args: append([]string{"/d", "/c", "git"}, append(commit, ">NUL", "2>&1")...)}) // not a word is printed
	run(true, Params{Command: "git", Args: []string{"submodule", "status"}})
	run(true, Params{Command: bash, Args: []string{"-c", "echo hello"}})
	run(true, Params{Command: filepath.Join(filepath.Dir(bash), "..", "..", "bin", "bash.exe"), Args: []string{"-c", "echo hello"}})
}
