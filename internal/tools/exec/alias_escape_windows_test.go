//go:build windows

package exec

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witness for gormlin_bugs:537, opt-in (GORMLIN_WITNESS_537=1) because it
// fails while the defect stands. A cmd root that types a name PATH resolves
// to a Microsoft Store App Execution Alias (pwsh, python3) starts a process
// with package identity; it and its children leave the kill-on-close job and
// outlive cancel. Through Prepare and the job launcher, the path exec takes,
// each case reports every process of its tree (image, packaged, pid, creation
// time) after Terminate and Close, and fails if any survived. Controls: the
// same cmd -> python -> ping with a PATH python that is not an alias, and the
// alias pwsh as the root itself (contained at cc01ed35e). Observed 2026-12-01:
// starting the package's real exe by path instead of the alias still gives it
// package identity and it still escapes, so redirecting the alias is no fix.
func TestStoreAliasTreeEndsWithTheJob(t *testing.T) {
	if os.Getenv("GORMLIN_WITNESS_537") != "1" {
		t.Skip("witness for gormlin_bugs:537; set GORMLIN_WITNESS_537=1 to run it")
	}
	w := newWinWorld(t)
	const pyPing = " -c __import__('subprocess').run(['ping','-n','30','127.0.0.1'])"
	cases := []struct {
		name, command string
		alias         bool // the case needs PATH to pick an alias (true) or a non-alias (false)
	}{
		{"pwsh", "pwsh -NoProfile -Command ping -n 30 127.0.0.1", true},
		{"python3", "python3" + pyPing, true},
		{"python", "python" + pyPing, false},
	}
	ran := 0
	for _, c := range cases {
		hit, isAlias := pathHit(os.Getenv("PATH"), c.name)
		t.Logf("PATH picks %s -> %q (app execution alias: %v)", c.name, hit, isAlias)
		if hit == "" || isAlias != c.alias {
			t.Logf("%s: case needs alias=%v here; skipped", c.name, c.alias)
			continue
		}
		for _, tier := range []seam.PermissionTier{seam.PermissionTierFull, seam.PermissionTierProject} {
			ran++
			w.cancelTree(t, tier, c.name, c.command)
		}
	}
	if hit, isAlias := pathHit(os.Getenv("PATH"), "pwsh"); isAlias {
		for _, tier := range []seam.PermissionTier{seam.PermissionTierFull, seam.PermissionTierProject} {
			ran++
			w.cancelTree(t, tier, "pwsh-root", hit, "-NoProfile", "-Command", "ping -n 30 127.0.0.1")
		}
	}
	if ran == 0 {
		t.Skip("no pwsh or python on PATH to witness with")
	}
	t.Logf("receipts:\n%s", aliasReceipts(w.logs.String()))
}

// cancelTree starts command under a cmd root (or, given direct args, as the
// root itself), waits for its ping, terminates and closes the job, then
// reports every process the tree held and kills any survivor.
func (w winWorld) cancelTree(t *testing.T, tier seam.PermissionTier, alias, command string, direct ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx = agentCtx(ctx, w.ws, tier)
	params := Params{Command: command, Runtime: "cmd", Workdir: w.ws}
	if len(direct) > 0 {
		params = Params{Command: command, Args: direct, Workdir: w.ws}
	}
	prepared, err := w.tool.Prepare(ctx, params)
	if err != nil {
		t.Fatalf("prepare %q: %v", command, err)
	}
	defer prepared.Release()
	out := &lockedBuffer{}
	proc, err := jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(w.logs, nil))).Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, b []byte) { out.Write(b) })
	if err != nil {
		t.Fatalf("launch %q: %v", command, err)
	}
	root := proc.Identity().PID
	var seen []treeProc
	defer func() {
		for _, p := range seen {
			kill(p)
		}
	}()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range descendants(root) {
			if !hasPID(seen, p) {
				seen = append(seen, p)
			}
		}
		if hasImage(seen, "PING.EXE") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !hasImage(seen, "PING.EXE") {
		proc.Close()
		t.Fatalf("[%s] %s: no ping under root %d within 45 s; tree %v; output %q", tier, alias, root, seen, out.String())
	}
	time.Sleep(500 * time.Millisecond) // let the tree settle before the last census
	for _, p := range descendants(root) {
		if !hasPID(seen, p) {
			seen = append(seen, p)
		}
	}
	terminated := time.Now()
	_ = proc.Terminate(ctx)
	waitCtx, waitCancel := context.WithTimeout(ctx, 20*time.Second)
	exit, waitErr := proc.Wait(waitCtx)
	waitCancel()
	_ = proc.Close()
	time.Sleep(time.Second)
	var survivors []string
	for _, p := range seen {
		state := "gone"
		if alive(p) {
			state = "ALIVE"
			survivors = append(survivors, p.name)
		}
		t.Logf("[%s] %-8s root=%d %-12s pid=%-6d ppid=%-6d created=%s after_cancel=%s packaged=%v image=%s",
			tier, alias, root, p.name, p.pid, p.ppid, p.created.Format("15:04:05.000"), state, p.packaged, p.image)
	}
	t.Logf("[%s] %s: terminate at %s, wait %v group_empty=%v err=%v",
		tier, alias, terminated.Format("15:04:05.000"), time.Since(terminated).Round(time.Millisecond), exit.GroupEmpty, waitErr)
	if len(survivors) > 0 {
		t.Errorf("[%s] %s: %v outlived terminate and close of the job (gormlin_bugs:537)", tier, alias, survivors)
	}
}

func hasPID(procs []treeProc, p treeProc) bool {
	for _, q := range procs {
		if q.pid == p.pid && q.created.Equal(p.created) {
			return true
		}
	}
	return false
}

func aliasReceipts(logs string) string {
	var lines []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "job process created") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
