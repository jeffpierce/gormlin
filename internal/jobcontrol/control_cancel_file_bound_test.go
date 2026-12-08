package jobcontrol

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// Dot's live-stop probe on PR #59, through the real Jobs store. A live stop is issued before its receipt is
// reserved, so when the receipt would put the job's file over the file bound the stop has still taken effect: the
// process gets one terminate request and the reply is a success. That reply carries the size and the bound of the
// receipt that was not saved, and no log line or reply says that nothing was stopped.
func TestLiveStopWhoseReceiptIsOverTheFileBoundSaysSoAndStillStops(t *testing.T) {
	ctx := context.Background()
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	admitted, err := store.Admit(ctx, seam.JobStartIntent{Owner: owner,
		Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool", PrincipalID: "p", HostID: "h"}})
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	info, err := os.Stat(filepath.Join(h.Files.Root(), "jobs", "command", string(target.JobID)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// The job's file as it stands is still read; the stop's receipt no longer fits.
	defer filestore.SetFileBoundForTest(int(info.Size()))()

	process := &recordingProcess{terminated: make(chan struct{}, 4)}
	e := &execution{job: admitted.Job, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{})}
	close(e.ready)
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	got, err := a.Cancel(ctx, stopper(target, "stop"))
	a.controls.Wait()
	if err != nil {
		t.Fatalf("live stop over the file bound: %v", err)
	}
	if process.calls.Load() != 1 {
		t.Fatalf("terminate requests = %d, want 1", process.calls.Load())
	}
	if got.Disposition != seam.JobCancelStopping || !got.Job.CancelRequested || got.Action.ReasonCode != "record_unavailable" {
		t.Fatalf("live stop reply %+v", got)
	}
	unsaved := got.Action.ReceiptNotSaved
	if unsaved == nil || unsaved.FileBound != info.Size() || unsaved.FileBytes <= info.Size() {
		t.Fatalf("unsaved receipt %+v, want its size over the %d-byte bound", unsaved, info.Size())
	}
	lines := logs.String()
	if !strings.Contains(lines, "job cancel record failed after the stop") {
		t.Fatalf("no record-failure line:\n%s", lines)
	}
	if strings.Contains(lines, "nothing was stopped") {
		t.Fatalf("a line says nothing was stopped after the stop was issued:\n%s", lines)
	}
}
