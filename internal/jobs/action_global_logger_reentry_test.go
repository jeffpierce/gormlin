package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type globalRecoveryReentry struct {
	slog.Handler
	store   *Store
	command seam.JobCancelCommand
	once    atomic.Bool
	result  chan error
}

func (h *globalRecoveryReentry) Handle(ctx context.Context, record slog.Record) error {
	if record.Message != "job action journal tail reconciled" || !h.once.CompareAndSwap(false, true) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := h.store.AdmitCancel(ctx, h.command)
	h.result <- err
	return nil
}

func TestGlobalRecoveryLoggerCanReplaySameKey(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	start := func(id string) seam.JobRecord {
		t.Helper()
		a, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(id), ToolCallID: "tool", PrincipalID: "p", HostID: "host"}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Job
	}
	first, second := start("first"), start("second")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "old", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		p := filepath.Join(dir, "history.jsonl")
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		return os.Truncate(p, info.Size()-1)
	}); err != nil {
		t.Fatal(err)
	}
	command := seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "new", Actor: actor}
	handler := &globalRecoveryReentry{Handler: slog.NewTextHandler(io.Discard, nil), store: s, command: command, result: make(chan error, 1)}
	s.log = slog.New(handler)
	if _, err := s.AdmitCancel(ctx, command); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-handler.result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("global recovery logger did not reenter")
	}
}
