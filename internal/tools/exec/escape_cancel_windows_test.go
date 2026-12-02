//go:build windows

package exec

import (
	"context"
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// gormlin_bugs:537. A cmd root that starts the Microsoft Store pwsh through
// its App Execution Alias: that pwsh and its ping are created outside every
// job. They outlived the cancel holding the output pipes, the job read
// group_empty, and the only trace was output_drain_timeout. Cancel must now end
// them, the job's exit must name them, and the output must drain.
// The same holds started by the real WindowsApps path: the exe still gets its
// package identity. Each scenario whose program is missing is skipped.
func TestCancelEndsDescendantsThatLeftTheJob(t *testing.T) {
	aliases := filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps`)
	pwshArgs := ` -NoProfile -Command "'inner started'; ping -n 60 127.0.0.1"`
	pyArgs := ` -c "import subprocess; print('inner started', flush=True); subprocess.run(['ping','-n','60','127.0.0.1'])"`
	scenarios := []struct{ name, exe, args string }{
		{"pwsh alias", filepath.Join(aliases, "pwsh.exe"), pwshArgs},
		{"pwsh real path", packageExe("Microsoft.PowerShell", "pwsh.exe"), pwshArgs},
		{"python3 alias", filepath.Join(aliases, "python3.exe"), pyArgs},
		{"python3 real path", packageExe("PythonSoftwareFoundation.PythonManager", "python3.exe"), pyArgs},
	}
	w := newWinWorld(t)
	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			if s.name == "python3 alias" {
				requirePython3Alias(t, aliases)
			}
			if _, err := os.Stat(s.exe); s.exe == "" || err != nil {
				t.Skipf("%q not present", s.exe)
			}
			script := filepath.Join(t.TempDir(), "run.cmd")
			if err := os.WriteFile(script, []byte("@\""+s.exe+"\""+s.args+"\r\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			cancelEscapedTree(t, w, script)
		})
	}
}

// Do not run the shell alias to check availability: Windows ships a placeholder
// that opens the Store even when no Python runtime is installed. Check the
// actual alias tag and the current user's Python Store registration instead.
func requirePython3Alias(t *testing.T, aliasDir string) {
	t.Helper()
	if hit, alias := pathHit(aliasDir, "python3"); hit == "" || !alias {
		t.Skip("python3 App Execution Alias not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := osexec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference = 'Stop'; (Get-AppxPackage -Name 'PythonSoftwareFoundation.Python*').Name`).CombinedOutput()
	if err != nil {
		t.Fatalf("query current user's Python AppX registrations: %v (output %q)", err, out)
	}
	if strings.TrimSpace(string(out)) == "" {
		t.Skip("python3 App Execution Alias is a Store placeholder; no Python AppX package is registered")
	}
}

// packageExe is exe in the installed package's folder, or "" when absent.
func packageExe(pkg, exe string) string {
	out, err := osexec.Command("powershell", "-NoProfile", "-Command", "(Get-AppxPackage "+pkg+").InstallLocation").Output()
	if dir := strings.TrimSpace(string(out)); err == nil && dir != "" {
		return filepath.Join(dir, exe)
	}
	return ""
}

// cancelEscapedTree runs script under a cmd root as a background exec job,
// cancels it once its ping runs, and checks the whole tree ended.
func cancelEscapedTree(t *testing.T, w winWorld, script string) {
	mark := len(w.logs.String())
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{EndpointID: "e", PrincipalID: "p", HostID: "h"}}
	authority, _ := drainAuthority(t, w)
	defer authority.Close(context.Background())
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	target := w.startArgsJob(t, authority, cmd, "/c", script)
	w.waitDrainOutput(t, authority, actor, target)
	time.Sleep(time.Second) // ping starts after the print
	status, err := authority.Status(context.Background(), actor, target)
	if err != nil || status.Job.Process == nil {
		t.Fatalf("status: %v", err)
	}
	tree := openProcessTree(t, status.Job.Process.PID)
	ping := false
	for _, p := range tree {
		ping = ping || strings.EqualFold(p.image, "PING.EXE")
		t.Logf("before cancel: %d<-%d %s", p.pid, p.ppid, p.image)
	}
	if !ping {
		t.Fatal("no ping under the root; the escape was not reproduced")
	}
	cancelled := time.Now()
	if _, err := authority.Cancel(context.Background(), seam.JobCancelCommand{JobTarget: target, CommandID: seam.NewOpaqueID(), Actor: actor}); err != nil {
		t.Fatal(err)
	}
	job := waitDrainTerminal(t, authority, actor, target, 30*time.Second)
	elapsed := time.Since(cancelled)
	time.Sleep(300 * time.Millisecond)
	var survivors []string
	for _, p := range tree {
		if r, _ := windows.WaitForSingleObject(p.handle, 0); r == uint32(windows.WAIT_TIMEOUT) {
			survivors = append(survivors, p.image)
		}
	}
	t.Logf("cancel settled after %v: outcome %q exit %s cause %q survivors %v", elapsed, job.Outcome, exitText(job.Exit), job.Cause, survivors)
	t.Log(processLines(w.logs.String()[mark:]))
	if len(survivors) > 0 {
		t.Errorf("processes survived the cancel: %v", survivors)
	}
	if strings.Contains(w.logs.String()[mark:], "output_drain_timeout") || job.Exit == nil || !job.Exit.OutputDrainComplete {
		t.Errorf("output did not drain")
	}
	if !strings.Contains(exitText(job.Exit), `"escaped_killed":[`) || !strings.Contains(strings.ToUpper(exitText(job.Exit)), "PING.EXE") {
		t.Errorf("the job's exit does not name the escaped ping as killed")
	}
}

func (w winWorld) startArgsJob(t *testing.T, authority *jobcontrol.Authority, command string, args ...string) seam.JobTarget {
	t.Helper()
	ctx := agentCtx(context.Background(), w.ws, seam.PermissionTierFull)
	p := Params{Command: command, Args: args, Workdir: w.ws, Background: true}
	prepared, err := w.tool.Prepare(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	producer := seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: seam.NewOpaqueID(), ToolCallID: "tc", ConfigRevision: seam.ConfigRevisionString("1")}
	result, err := startBackground(ctx, authority, producer, p, prepared)
	if err != nil {
		t.Fatal(err)
	}
	var admitted BackgroundResult
	if err := json.Unmarshal([]byte(result.Content), &admitted); err != nil {
		t.Fatal(err)
	}
	return seam.JobTarget{JobID: admitted.JobID, JobAttemptID: admitted.JobAttemptID}
}

type treeProcess struct {
	pid, ppid uint32
	image     string
	handle    windows.Handle
}

// openProcessTree opens root's descendants by parent pid, independent of any
// job. Every one still running when the test ends is terminated.
func openProcessTree(t *testing.T, root uint32) []treeProcess {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var all []treeProcess
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		all = append(all, treeProcess{pid: e.ProcessID, ppid: e.ParentProcessID, image: windows.UTF16ToString(e.ExeFile[:])})
	}
	in := map[uint32]bool{root: true}
	var tree []treeProcess
	for changed := true; changed; {
		changed = false
		for _, p := range all {
			if in[p.ppid] && !in[p.pid] && p.pid != p.ppid {
				h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
				if err != nil {
					continue
				}
				in[p.pid], changed = true, true
				p.handle = h
				tree = append(tree, p)
			}
		}
	}
	t.Cleanup(func() {
		for _, p := range tree {
			if r, _ := windows.WaitForSingleObject(p.handle, 0); r == uint32(windows.WAIT_TIMEOUT) {
				_ = windows.TerminateProcess(p.handle, 1)
				t.Logf("cleanup terminated surviving %d %s", p.pid, p.image)
			}
			windows.CloseHandle(p.handle)
		}
	})
	return tree
}
