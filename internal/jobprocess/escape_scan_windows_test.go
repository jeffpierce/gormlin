//go:build windows

package jobprocess

import (
	"context"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// An escapee that ends while the job runs is detected once. Its handle, kept
// for the job's result, keeps it in the process walk; it must not be taken for
// a new escapee on every later scan (escwatch review, defect 1).
func TestEndedEscapeeIsCountedOnce(t *testing.T) {
	alias := filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\pwsh.exe`)
	if _, err := os.Stat(alias); err != nil {
		t.Skip("no Microsoft Store pwsh alias on this machine")
	}
	logs := &lockedBuffer{}
	script := filepath.Join(t.TempDir(), "run.cmd")
	body := "@\"" + alias + "\" -NoProfile -Command \"Start-Sleep -Milliseconds 1500\"\r\n@ping -n 11 127.0.0.1 >nul\r\n"
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, nil))), cmd, &capture{}, "/c", script)
	exit := waitExit(t, p)
	detections := strings.Count(logs.String(), "job descendant left the job; tracking it")
	t.Logf("detections=%d escaped=%v killed=%v survived=%v", detections, exit.EscapedSeen, exit.EscapedKilled, exit.EscapedSurvived)
	if detections != 1 || len(exit.EscapedSeen) != 1 || !exit.GroupEmpty {
		t.Fatalf("one ended escapee was not reported exactly once\n%s", logs.String())
	}
}

// A stale walk can name, under a tree member, a pid that is by now another
// process. Here it names an unrelated process this test started, newer than
// the job's root and outside its job: termination must not end it (escwatch
// review, defect 2).
func TestStaleWalkDoesNotKillUnrelatedProcess(t *testing.T) {
	logs := &lockedBuffer{}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))), cmd, &capture{}, "/c", "ping -n 30 127.0.0.1 >nul")
	time.Sleep(100 * time.Millisecond) // the unrelated process is created after the root
	other := osexec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"), "-n", "30", "127.0.0.1")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	real := listChildren
	listChildren = func() (map[uint32][]procEntry, error) {
		m, err := real()
		if m != nil {
			m[p.id.PID] = append(m[p.id.PID], procEntry{pid: uint32(other.Process.Pid)})
		}
		return m, err
	}
	t.Cleanup(func() { listChildren = real })
	time.Sleep(600 * time.Millisecond) // a few scans see the stale entry
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	exit := waitExit(t, p)
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(other.Process.Pid))
	if err != nil {
		t.Fatalf("open the unrelated process: %v", err)
	}
	defer windows.CloseHandle(h)
	r, _ := windows.WaitForSingleObject(h, 0)
	t.Logf("unrelated pid %d running=%v escaped=%v killed=%v", other.Process.Pid, r == uint32(windows.WAIT_TIMEOUT), exit.EscapedSeen, exit.EscapedKilled)
	if r != uint32(windows.WAIT_TIMEOUT) || len(exit.EscapedSeen) > 0 {
		t.Fatalf("an unrelated process was taken for an escapee\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "not its child") {
		t.Fatalf("the rejected match left no debug line\n%s", logs.String())
	}
}

// Witness, not a gate (GORMLIN_WITNESS_537_LIMIT=1): a middle escapee that
// starts a long child and ends at once. The Store python3 alias starts python,
// which starts ping -n 60 and exits; the cmd root stays. Terminate at 1.2 s.
// It counts the runs whose ping outlived the termination, and ends any it finds.
func TestWitnessShortLivedMiddleEscapee(t *testing.T) {
	alias := filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\python3.exe`)
	if os.Getenv("GORMLIN_WITNESS_537_LIMIT") != "1" {
		t.Skip("witness only")
	}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	runs, started, survived, scans, scanUS := 12, 0, 0, 0, 0
	for i := 0; i < runs; i++ {
		dir := t.TempDir()
		pidFile := filepath.Join(dir, "pid")
		body := "@\"" + alias + "\" -c \"import subprocess;p=subprocess.Popen(['ping','-n','60','127.0.0.1']);open(r'" + pidFile + "','w').write(str(p.pid))\"\r\n@ping -n 30 127.0.0.1 >nul\r\n"
		script := filepath.Join(dir, "run.cmd")
		if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		logs := &lockedBuffer{}
		runStart := time.Now()
		p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, nil))), cmd, &capture{}, "/c", script)
		time.Sleep(1200 * time.Millisecond)
		_ = p.Terminate(context.Background())
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		exit, waitErr := p.Wait(ctx) // an output_drain_timeout is part of what is counted
		cancel()
		_ = p.Close()
		alive := false
		if raw, err := os.ReadFile(pidFile); err == nil {
			started++
			alive = endIfOurs(t, string(raw), runStart)
		}
		if alive {
			survived++
		}
		if m := regexp.MustCompile(`escape_scans=(\d+) escape_scan_us=(\d+)`).FindStringSubmatch(logs.String()); m != nil {
			n, _ := strconv.Atoi(m[1])
			us, _ := strconv.Atoi(m[2])
			scans, scanUS = scans+n, scanUS+us
		}
		t.Logf("run %d: grandchild survived=%v group_empty=%v drain=%v escaped=%v killed=%v wait_err=%v", i, alive, exit.GroupEmpty, exit.OutputDrainComplete, exit.EscapedSeen, exit.EscapedKilled, waitErr)
	}
	t.Logf("survived %d of %d runs whose ping started (%d runs); %d scans, %d us scanning", survived, started, runs, scans, scanUS)
}

// endIfOurs reports whether the pid python wrote still runs as a PING.EXE
// created in this run, and ends it if so.
func endIfOurs(t *testing.T, pidText string, runStart time.Time) bool {
	pid, err := strconv.Atoi(strings.TrimSpace(pidText))
	if err != nil {
		return false
	}
	n := openNode(uint32(pid), 0, "", 0)
	if n == nil {
		return false
	}
	defer windows.CloseHandle(n.handle)
	created := time.Unix(0, (n.created-116444736000000000)*100)
	if !n.running() || !strings.EqualFold(n.image, "PING.EXE") || created.Before(runStart) {
		return false
	}
	_ = windows.TerminateProcess(n.handle, 1)
	return true
}
