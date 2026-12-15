package jobcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// refusingProcess is a live job whose every terminate request fails outright (not unconfirmed).
type refusingProcess struct {
	panicBoundaryProcess
	calls atomic.Int32
}

func (p *refusingProcess) Terminate(context.Context) error {
	p.calls.Add(1)
	return errors.New("terminate refused by the test process")
}

// liveStopRig is one live job in the real Jobs store, served by an Authority whose execution is process.
type liveStopRig struct {
	a      *Authority
	target seam.JobTarget
	file   string
	logs   *lockedBuffer
}

func newLiveStopRig(t *testing.T, process seam.JobProcess) liveStopRig {
	t.Helper()
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	admitted, err := store.Admit(context.Background(), seam.JobStartIntent{Owner: owner,
		Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool", PrincipalID: "p", HostID: "h"}})
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	e := &execution{job: admitted.Job, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{})}
	close(e.ready)
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	return liveStopRig{a: a, target: target, file: filepath.Join(h.Files.Root(), "jobs", "command", string(target.JobID)+".json"), logs: logs}
}

func (r liveStopRig) fileSize(t *testing.T) int64 {
	t.Helper()
	info, err := os.Stat(r.file)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func (r liveStopRig) stop(t *testing.T, id string) seam.JobCancelAdmission {
	t.Helper()
	got, err := r.a.Cancel(context.Background(), stopper(r.target, id))
	r.a.controls.Wait()
	if err != nil {
		t.Fatalf("live stop %s: %v", id, err)
	}
	return got
}

// Dot's live-stop probe on PR #59, through the real Jobs store. A live stop is issued before its receipt is
// reserved, so when the receipt would put the job's file over the file bound the stop has still taken effect: the
// process gets one terminate request and the reply is a success. That reply carries the size and the bound of the
// receipt that was not saved, and no log line or reply says that nothing was stopped.
func TestLiveStopWhoseReceiptIsOverTheFileBoundSaysSoAndStillStops(t *testing.T) {
	process := &recordingProcess{terminated: make(chan struct{}, 4)}
	rig := newLiveStopRig(t, process)
	size := rig.fileSize(t)
	// The job's file as it stands is still read; the stop's receipt no longer fits.
	defer filestore.SetFileBoundForTest(int(size))()

	got := rig.stop(t, "stop")
	if process.calls.Load() != 1 {
		t.Fatalf("terminate requests = %d, want 1", process.calls.Load())
	}
	if got.Disposition != seam.JobCancelStopping || !got.Job.CancelRequested || got.Action.State != seam.JobActionRequested ||
		got.Action.ReasonCode != "receipt_not_saved" {
		t.Fatalf("live stop reply %+v", got)
	}
	unsaved := got.Action.ReceiptNotSaved
	if unsaved == nil || unsaved.FileBound != size || unsaved.FileBytes <= size {
		t.Fatalf("unsaved receipt %+v, want its size over the %d-byte bound", unsaved, size)
	}
	lines := rig.logs.String()
	if !strings.Contains(lines, "job cancel record failed after the stop") {
		t.Fatalf("no record-failure line:\n%s", lines)
	}
	if strings.Contains(lines, "nothing was stopped") {
		t.Fatalf("a line says nothing was stopped after the stop was issued:\n%s", lines)
	}
}

func TestLiveStopWhoseRefusalIsReplayedThenRetried(t *testing.T) {
	refusal := errors.New("terminate refused")
	p := &scriptedProcess{answers: []error{refusal, refusal}}
	rig := newLiveStopRig(t, p)
	first := rig.stop(t, "one")
	if first.Disposition != seam.JobCancelStopFailed || p.calls.Load() != 2 {
		t.Fatalf("first request and follow-up: %s, calls=%d", first.Disposition, p.calls.Load())
	}
	replay := rig.stop(t, "one")
	if !replay.Replayed || replay.Action.State != seam.JobActionFailed || replay.Disposition != seam.JobCancelStopFailed ||
		replay.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID || p.calls.Load() != 2 {
		t.Fatalf("replay: %s, action=%s, calls=%d", replay.Disposition, replay.Action.State, p.calls.Load())
	}
	retry := rig.stop(t, "two")
	if retry.Replayed || retry.Disposition != seam.JobCancelStopping || p.calls.Load() != 3 {
		t.Fatalf("retry: %s, calls=%d", retry.Disposition, p.calls.Load())
	}
	if saved := rig.stop(t, "two"); !saved.Replayed || saved.Action.State != seam.JobActionRequested || p.calls.Load() != 3 {
		t.Fatalf("replayed retry: %s, calls=%d", saved.Action.State, p.calls.Load())
	}
	if earlier := rig.stop(t, "one"); earlier.Disposition != seam.JobCancelStopFailed || p.calls.Load() != 3 {
		t.Fatalf("earlier refusal: %s, calls=%d", earlier.Disposition, p.calls.Load())
	}
}

func TestStopReplayAcrossLiveIndexLimit(t *testing.T) {
	p := &refusingProcess{}
	rig := newLiveStopRig(t, p)
	for i := 0; i <= seam.JobMaxActionsPerJob; i++ {
		if got := rig.stop(t, fmt.Sprintf("stop-%d", i)); got.Disposition != seam.JobCancelStopFailed || got.Replayed {
			t.Fatalf("stop %d: %+v", i, got)
		}
	}
	calls := p.calls.Load()
	for _, i := range []int{0, seam.JobMaxActionsPerJob} {
		got := rig.stop(t, fmt.Sprintf("stop-%d", i))
		if !got.Replayed || got.Disposition != seam.JobCancelStopFailed || p.calls.Load() != calls {
			t.Fatalf("replay %d: %s, calls=%d, expected %d", i, got.Disposition, p.calls.Load(), calls)
		}
	}
}

func TestLiveStopWhoseReceiptIsSavedStillReportsTerminateFailure(t *testing.T) {
	process := &refusingProcess{}
	rig := newLiveStopRig(t, process)
	for _, id := range []string{"stop", "stop-again"} {
		got := rig.stop(t, id)
		if got.Disposition != seam.JobCancelStopFailed || got.Action.State != seam.JobActionAdmitted || got.Action.Receipt.ReceiptID == "" {
			t.Fatalf("%s: expected stop_failed with its saved admission, got %+v", id, got)
		}
		replay := rig.stop(t, id)
		if !replay.Replayed || replay.Disposition != seam.JobCancelStopFailed || replay.Action.State != seam.JobActionFailed ||
			replay.Action.Receipt.ReceiptID != got.Action.Receipt.ReceiptID || replay.Action.ReasonCode != "termination_request_failed" {
			t.Fatalf("%s: replay lost the follow-up failure or original receipt: %+v", id, replay)
		}
	}
}

// Dot's pass-3 probe (a) on PR #59: the process refuses both terminate requests (the stop's own and its follow-up)
// and the real Jobs store refuses the receipt for the file bound. Nothing was stopped, so neither the reply nor any
// log line may say it was: the action is failed, not termination_requested, and the stop's decision is
// terminate_failed. The receipt's refusal still carries its size and bound.
func TestLiveStopWhoseTerminateFailsNeverSaysItStopped(t *testing.T) {
	process := &refusingProcess{}
	rig := newLiveStopRig(t, process)
	size := rig.fileSize(t)
	defer filestore.SetFileBoundForTest(int(size))()

	got := rig.stop(t, "stop")
	if process.calls.Load() != 2 {
		t.Fatalf("terminate requests = %d, want the stop's and its follow-up's", process.calls.Load())
	}
	if got.Action.State != seam.JobActionFailed {
		t.Fatalf("action state %q after both terminate requests failed, want %q (reply %+v)", got.Action.State, seam.JobActionFailed, got)
	}
	if got.Action.ReasonCode != "receipt_not_saved" || got.Action.ReceiptNotSaved == nil || got.Action.ReceiptNotSaved.FileBound != size {
		t.Fatalf("receipt refusal lost: %+v", got.Action)
	}
	// Dot's pass-4 blocker: the Jobs panel's notice is chosen from the disposition, so it must say the stop failed,
	// not stopping ("Stop sent"), and a repeat that fails again must not become already_stopping ("already being
	// stopped"). The notice itself is asserted in frontend/tests/jobs-panel-stop-failed.test.mjs.
	if got.Disposition != seam.JobCancelStopFailed {
		t.Fatalf("disposition %q after both terminate requests failed, want %q", got.Disposition, seam.JobCancelStopFailed)
	}
	again := rig.stop(t, "stop-again")
	if again.Action.State != seam.JobActionFailed || again.Disposition != seam.JobCancelStopFailed {
		t.Fatalf("repeated failed stop: state %q disposition %q, want %q %q", again.Action.State, again.Disposition,
			seam.JobActionFailed, seam.JobCancelStopFailed)
	}
	lines := rig.logs.String()
	for _, claim := range []string{"the job was stopped", "decision=stopping"} {
		if strings.Contains(lines, claim) {
			t.Fatalf("a line claims %q although both terminate requests failed:\n%s", claim, lines)
		}
	}
	if !strings.Contains(lines, "decision=terminate_failed") {
		t.Fatalf("no line reports the failed terminate request:\n%s", lines)
	}
}

// Dot's pass-3 probe (b) on PR #59: a stop's receipt is saved, then the job's file grows past what its readers take
// (the bound is lowered under it) and the same command is replayed. The read refusal is not a write refusal: the
// receipt is on disk, so the reply must not say it was not saved, nor report the read probe's bound+1 as a file
// size. Its status is unknown to this request, and the reply says so (record_unavailable) and nothing more.
func TestReplayedStopWhoseReadIsRefusedDoesNotSayItsSavedReceiptWasNotSaved(t *testing.T) {
	process := &recordingProcess{terminated: make(chan struct{}, 4)}
	rig := newLiveStopRig(t, process)
	saved := rig.stop(t, "stop")
	if saved.Action.ReceiptNotSaved != nil || saved.Action.ReasonCode == "record_unavailable" {
		t.Fatalf("first stop was not recorded: %+v", saved.Action)
	}
	size := rig.fileSize(t)
	defer filestore.SetFileBoundForTest(int(size) - 1)()

	got := rig.stop(t, "stop")
	if got.Action.ReceiptNotSaved != nil {
		t.Fatalf("a read refusal said the saved receipt was not saved: %+v", *got.Action.ReceiptNotSaved)
	}
	if got.Action.ReasonCode != "record_unavailable" {
		t.Fatalf("reason %q, want record_unavailable (receipt status unknown)", got.Action.ReasonCode)
	}
	lines := rig.logs.String()
	if strings.Contains(lines, "receipt was not saved") {
		t.Fatalf("a line says the saved receipt was not saved:\n%s", lines)
	}
	if !strings.Contains(lines, "whether its action receipt was saved is unknown") {
		t.Fatalf("no line says the receipt's status is unknown:\n%s", lines)
	}
}
