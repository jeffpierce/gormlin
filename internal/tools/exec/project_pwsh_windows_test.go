//go:build windows

package exec

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/portablepwsh"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Project commands get Gormlin's own PowerShell and nothing else; the other
// tiers and the other runtimes keep the runtime table.
func TestProjectPwshSelection(t *testing.T) {
	ws := t.TempDir()
	table := newTable()
	table.setResolved(Pwsh, Runtime{ID: Pwsh, Path: `C:\table\pwsh.exe`, Argv: argvPwsh})
	table.setResolved(Cmd, Runtime{ID: Cmd, Path: `C:\table\cmd.exe`, Argv: argvCmd})
	calls, refuse := 0, error(nil)
	tool := New(table, nil)
	tool.projectPwsh = func(context.Context, func(string)) (ProjectShell, error) {
		calls++
		return ProjectShell{Pwsh: `C:\own\pwsh.exe`}, refuse
	}
	for _, c := range []struct {
		tier    seam.PermissionTier
		runtime string
		want    string
	}{
		{seam.PermissionTierProject, "", `C:\own\pwsh.exe`},
		{seam.PermissionTierProject, "pwsh", `C:\own\pwsh.exe`},
		{seam.PermissionTierProject, "cmd", `C:\table\cmd.exe`},
		{seam.PermissionTierFull, "", `C:\table\pwsh.exe`},
		{seam.PermissionTierFull, "pwsh", `C:\table\pwsh.exe`},
		{seam.PermissionTierPlan, "pwsh", `C:\table\pwsh.exe`},
	} {
		got, err := tool.Prepare(agentCtx(context.Background(), ws, c.tier), Params{Command: "x", Runtime: c.runtime})
		if err != nil || got.Executable != c.want {
			t.Errorf("%s runtime %q: %q %v, want %q", c.tier, c.runtime, got.Executable, err, c.want)
		}
	}
	if calls != 2 {
		t.Errorf("Gormlin's PowerShell was asked for %d times, want 2", calls)
	}
	refuse = &portablepwsh.Error{Version: "9", Stage: portablepwsh.StageDownload, Cause: errors.New("offline"), Action: "Connect."}
	got, err := tool.Prepare(agentCtx(context.Background(), ws, seam.PermissionTierProject), Params{Command: "x"})
	var typed *portablepwsh.Error
	if !errors.As(err, &typed) || got.Executable != "" {
		t.Errorf("refusal: %q %v", got.Executable, err)
	}
}

// Witness for gormlin_bugs:537 with Gormlin's own PowerShell, opt-in because it
// downloads about 110 MB: through Prepare and the job launcher, the path a
// Project command takes, every process it starts stays in the job, carries the
// sandbox token and ends when the job is terminated.
func TestProjectPwshTreeStaysInTheJob(t *testing.T) {
	if os.Getenv("GORMLIN_WITNESS_PORTABLE_PWSH") != "1" {
		t.Skip("downloads PowerShell from GitHub; set GORMLIN_WITNESS_PORTABLE_PWSH=1 to run it")
	}
	w := newWinWorld(t)
	// portablepwsh creates its key; leave this user's registry as it was.
	for _, path := range []string{`Software\Gormlin`, `Software\Gormlin\ProjectHKCU`} {
		if key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE); err == nil {
			key.Close()
		} else {
			defer registry.DeleteKey(registry.CURRENT_USER, path)
		}
	}
	log := slog.New(slog.NewTextHandler(w.logs, nil))
	manager := portablepwsh.New(filepath.Join(t.TempDir(), "runtimes"), log)
	w.tool.projectPwsh = func(ctx context.Context, progress func(string)) (ProjectShell, error) {
		ready, err := manager.Ensure(ctx, progress)
		return ProjectShell{Pwsh: ready.Pwsh, HookEnv: ready.HookEnv()}, err
	}
	ctx, cancel := context.WithTimeout(agentCtx(context.Background(), w.ws, seam.PermissionTierProject), 5*time.Minute)
	defer cancel()
	prepared, err := w.tool.Prepare(ctx, Params{Command: "whoami /groups | findstr S-1-16-; Start-Process ping -ArgumentList '-n 60 127.0.0.1' -NoNewWindow; cmd /c ping -n 60 127.0.0.1", Workdir: w.ws})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	defer prepared.Release()
	out := &lockedBuffer{}
	proc, err := jobprocess.NewWithLogger(log).Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, b []byte) { out.Write(b) })
	if err != nil {
		t.Fatal(err)
	}
	var tree []treeProc
	defer func() {
		proc.Close()
		for _, p := range tree {
			kill(p)
		}
	}()
	pings := func() (n int) {
		for _, p := range tree {
			if strings.EqualFold(p.name, "PING.EXE") {
				n++
			}
		}
		return n
	}
	for deadline := time.Now().Add(45 * time.Second); pings() < 2; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("tree %v output %q", tree, out)
		}
		tree = descendants(proc.Identity().PID)
	}
	time.Sleep(time.Second) // give the escape watch its scans
	if err := proc.Terminate(ctx); err != nil {
		t.Fatal(err)
	}
	exit, err := proc.Wait(ctx)
	t.Logf("wait: err=%v group_empty=%v escaped_seen=%v output drained=%v", err, exit.GroupEmpty, exit.EscapedSeen, exit.OutputDrainComplete)
	if err != nil || !exit.GroupEmpty || len(exit.EscapedSeen) != 0 {
		t.Errorf("the tree left the job: %+v %v", exit, err)
	}
	for _, p := range tree {
		t.Logf("%-12s pid=%d ppid=%d packaged=%v alive=%v image=%s", p.name, p.pid, p.ppid, p.packaged, alive(p), p.image)
		if alive(p) || p.packaged {
			t.Errorf("%s (%d): alive=%v packaged=%v", p.name, p.pid, alive(p), p.packaged)
		}
	}
	if !strings.Contains(out.String(), "S-1-16-4096") {
		t.Errorf("a child does not carry the Low integrity token: %q", out)
	}
	t.Logf("output: %s", out)
}
