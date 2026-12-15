//go:build windows || darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/nativealert"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// takeoverRig drives claimTakeover on a real temp profile root with a fake
// clock: every wait advances time, so the 30 s budgets run instantly.
type takeoverRig struct {
	t        *testing.T
	root     string
	owner    *singleinstance.Holder // the "running Gormlin"; closing it releases the profile
	logs     *bytes.Buffer
	clock    time.Time
	waits    int
	onWait   func(n int)
	deps     takeoverDeps
	alerts   []nativealert.Alert
	ended    []uint32
	opened   int
	forwards int
}

func newTakeoverRig(t *testing.T) *takeoverRig {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &takeoverRig{t: t, root: filepath.Join(t.TempDir(), "profile"), logs: &bytes.Buffer{}, clock: time.Unix(1_000_000, 0)}
	owner, err := singleinstance.Acquire(r.root, quiet)
	if err != nil || !owner.Primary() {
		t.Fatalf("claim the running owner: %v", err)
	}
	r.owner = owner
	t.Cleanup(func() { _ = owner.Close() })
	log := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.deps = takeoverDeps{
		log:        log,
		acquire:    func() (*singleinstance.Holder, error) { return singleinstance.Acquire(r.root, quiet) },
		forward:    func(string, time.Duration) (uint32, error) { r.forwards++; return 4242, nil },
		probe:      func(time.Duration) (uint32, error) { return 0, errors.New("no answer") },
		markerPID:  func() uint32 { return 0 },
		image:      func(uint32) (string, bool) { return "gormlin.exe", true },
		confirm:    func(nativealert.Alert) (bool, error) { t.Fatal("unexpected confirm"); return false, nil },
		alert:      func(a nativealert.Alert) error { r.alerts = append(r.alerts, a); return nil },
		endProcess: func(pid uint32) error { r.ended = append(r.ended, pid); return r.owner.Close() },
		now:        func() time.Time { return r.clock },
		wait: func(ctx context.Context, d time.Duration) error {
			r.waits++
			r.clock = r.clock.Add(d)
			if r.onWait != nil {
				r.onWait(r.waits)
			}
			return ctx.Err()
		},
	}
	return r
}

func (r *takeoverRig) releaseOwnerAfter(waits int) {
	r.onWait = func(n int) {
		if n == waits {
			_ = r.owner.Close()
		}
	}
}

var (
	restartMode = takeoverMode{prefix: "app.restart", restart: true, payload: restartInstancePayload}
	launchMode  = takeoverMode{prefix: "app.launch", payload: "singleinstance:focus"}
)

func TestRestartWaitsWhenOwnerAnswersShuttingDownThenAcquires(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.forward = func(string, time.Duration) (uint32, error) {
		r.forwards++
		return 4242, singleinstance.ErrOwnerShuttingDown
	}
	r.releaseOwnerAfter(5)
	holder, forwarded, err := claimTakeover(context.Background(), restartMode, r.deps)
	if err != nil || forwarded || !holder.Primary() {
		t.Fatalf("want primary after owner released: holder=%v forwarded=%v err=%v", holder, forwarded, err)
	}
	defer holder.Close()
	out := r.logs.String()
	for _, want := range []string{"app.restart.successor_started", "decision=owner_already_shutting_down", "owner_pid=4242", "app.restart.profile_acquired"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if r.forwards != 1 || len(r.alerts) != 0 {
		t.Fatalf("restart must be forwarded once and show nothing: forwards=%d alerts=%v", r.forwards, r.alerts)
	}
}

func TestTimedLaunchDeadlineLeavesOwnerAlone(t *testing.T) {
	for _, restart := range []bool{false, true} {
		r := newTakeoverRig(t)
		if !restart {
			r.deps.forward = func(string, time.Duration) (uint32, error) { return 4242, singleinstance.ErrOwnerShuttingDown }
		}
		confirmations := 0
		r.deps.confirm = func(nativealert.Alert) (bool, error) { confirmations++; return false, nil }
		mode := cliFlags{restartRunning: restart, exitAfterSeconds: 5}.takeoverMode()
		holder, forwarded, err := claimTakeover(context.Background(), mode, r.deps)
		if holder != nil || forwarded || err == nil || errors.Is(err, errTakeoverHandled) ||
			confirmations != 0 || len(r.alerts) != 0 || len(r.ended) != 0 || !r.owner.Primary() ||
			!strings.Contains(r.logs.String(), "timed_launch_exited_without_prompt_or_ending_owner") {
			t.Errorf("restart=%t err=%v confirms=%d alerts=%d ended=%v logs=%s", restart, err, confirmations, len(r.alerts), r.ended, r.logs)
		}
	}
}

func TestRestartDeadlineAsksAndEndsOwnerOnlyWhenPersonSaysYes(t *testing.T) {
	r := newTakeoverRig(t)
	var prompt nativealert.Alert
	r.deps.confirm = func(a nativealert.Alert) (bool, error) { prompt = a; return true, nil }
	holder, _, err := claimTakeover(context.Background(), restartMode, r.deps)
	if err != nil || !holder.Primary() {
		t.Fatalf("want primary after the owner was ended: err=%v", err)
	}
	defer holder.Close()
	if len(r.ended) != 1 || r.ended[0] != 4242 {
		t.Fatalf("owner end calls = %v, want [4242]", r.ended)
	}
	if !strings.Contains(prompt.Body, "process 4242") || !strings.Contains(prompt.Body, "did not exit") {
		t.Fatalf("prompt does not name the owner in plain words: %q", prompt.Body)
	}
	out := r.logs.String()
	for _, want := range []string{"app.restart.gave_up", "owner_pid=4242", "app.restart.end_prompt_shown", "app.restart.owner_ended"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestRestartDeadlineNoKeepsOwnerRunningAndSaysItIsHandled(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.confirm = func(nativealert.Alert) (bool, error) { return false, nil }
	_, _, err := claimTakeover(context.Background(), restartMode, r.deps)
	if !errors.Is(err, errTakeoverHandled) || len(r.ended) != 0 {
		t.Fatalf("declined end must leave the owner alone and be marked handled: err=%v ended=%v", err, r.ended)
	}
	if !strings.Contains(r.logs.String(), "app.restart.end_declined") {
		t.Fatalf("decline not logged:\n%s", r.logs.String())
	}
}

func TestRestartDeadlineUnidentifiedOwnerIsNeverOfferedForEnding(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.image = func(uint32) (string, bool) { return "notepad.exe", true }
	_, _, err := claimTakeover(context.Background(), restartMode, r.deps)
	if !errors.Is(err, errTakeoverHandled) || len(r.ended) != 0 || len(r.alerts) != 1 {
		t.Fatalf("a non-Gormlin pid must only be reported: err=%v ended=%v alerts=%v", err, r.ended, r.alerts)
	}
	if !strings.Contains(r.alerts[0].Body, "no longer looks like Gormlin") {
		t.Fatalf("message body: %q", r.alerts[0].Body)
	}
}

func TestRestartDeadlineWhenNoMessageCanBeShownReturnsTheRealCause(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.confirm = func(nativealert.Alert) (bool, error) { return false, nativealert.ErrConfirmUnsupported }
	r.deps.alert = func(nativealert.Alert) error { return nativealert.ErrNoAlertTool }
	_, _, err := claimTakeover(context.Background(), restartMode, r.deps)
	if err == nil || errors.Is(err, errTakeoverHandled) {
		t.Fatalf("an unshown message must not be marked handled: %v", err)
	}
	if !strings.Contains(r.logs.String(), "message_unavailable") {
		t.Fatalf("missing cause line:\n%s", r.logs.String())
	}
}

func TestRestartDeadlineFallsBackToExitMarkerPid(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.forward = func(string, time.Duration) (uint32, error) { return 0, nil }
	r.deps.markerPID = func() uint32 { return 777 }
	r.deps.confirm = func(a nativealert.Alert) (bool, error) {
		if !strings.Contains(a.Body, "process 777") {
			t.Errorf("prompt should name the marker pid: %q", a.Body)
		}
		return false, nil
	}
	_, _, _ = claimTakeover(context.Background(), restartMode, r.deps)
	if !strings.Contains(r.logs.String(), "owner_pid_source=exit_marker") {
		t.Fatalf("pid source not logged:\n%s", r.logs.String())
	}
}

func TestOrdinaryLaunchWaitsForShuttingDownOwnerThenStartsNormally(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.forward = func(string, time.Duration) (uint32, error) {
		r.forwards++
		return 4242, singleinstance.ErrOwnerShuttingDown
	}
	r.deps.openLog = func() *slog.Logger { r.opened++; return r.deps.log }
	r.releaseOwnerAfter(8)
	holder, forwarded, err := claimTakeover(context.Background(), launchMode, r.deps)
	if err != nil || forwarded || !holder.Primary() {
		t.Fatalf("a launch against a quitting owner must become primary: forwarded=%v err=%v", forwarded, err)
	}
	defer holder.Close()
	if r.opened != 1 || !strings.Contains(r.logs.String(), "app.launch.owner_shutting_down") {
		t.Fatalf("successor log opened %d times; log:\n%s", r.opened, r.logs.String())
	}
}

func TestOrdinaryLaunchWaitRunningOutShowsTheMessage(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.forward = func(string, time.Duration) (uint32, error) { return 4242, singleinstance.ErrOwnerShuttingDown }
	r.deps.confirm = func(nativealert.Alert) (bool, error) { return false, nil }
	_, _, err := claimTakeover(context.Background(), launchMode, r.deps)
	if !errors.Is(err, errTakeoverHandled) || !strings.Contains(r.logs.String(), "app.launch.gave_up") {
		t.Fatalf("err=%v log:\n%s", err, r.logs.String())
	}
}

func TestOrdinaryLaunchForwardedToLiveOwnerCreatesNoLogFile(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.openLog = func() *slog.Logger { r.opened++; return r.deps.log }
	holder, forwarded, err := claimTakeover(context.Background(), launchMode, r.deps)
	if err != nil || !forwarded || holder == nil {
		t.Fatalf("forwarded=%v err=%v", forwarded, err)
	}
	if r.opened != 0 {
		t.Fatal("an ordinary delivered forward must not open the successor log")
	}
}

func TestOrdinaryLaunchNoListenerKeepsTheOriginalDeadline(t *testing.T) {
	r := newTakeoverRig(t)
	r.deps.forward = func(string, time.Duration) (uint32, error) { return 0, singleinstance.ErrNoPrimary }
	_, _, err := claimTakeover(context.Background(), launchMode, r.deps)
	if err == nil || errors.Is(err, errTakeoverHandled) || !strings.Contains(err.Error(), "handoff deadline") {
		t.Fatalf("err=%v", err)
	}
}

func TestSuccessorLogIsASiblingFileAndAppends(t *testing.T) {
	root := t.TempDir()
	early := slog.New(slog.NewTextHandler(io.Discard, nil))
	for i := 0; i < 2; i++ {
		log, closeLog := openSuccessorLog(root, early)
		log.Info("app.restart.waiting", "owner_pid", 1)
		closeLog()
	}
	raw, err := os.ReadFile(filepath.Join(root, "logs", successorLogName))
	if err != nil || strings.Count(string(raw), "app.restart.waiting") != 2 {
		t.Fatalf("successor log: err=%v content=%q", err, raw)
	}
	if successorLogName == logFileName {
		t.Fatal("the successor must not share the owner's rotating log file")
	}
}
