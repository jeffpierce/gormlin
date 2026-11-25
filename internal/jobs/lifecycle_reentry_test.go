package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lifecycleReentryHandler struct {
	mu      sync.Mutex
	service *joblifecycle.Service
	owner   *Store
	seen    map[string]int
	err     error
}

func (h *lifecycleReentryHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *lifecycleReentryHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *lifecycleReentryHandler) WithGroup(string) slog.Handler            { return h }
func (h *lifecycleReentryHandler) Handle(ctx context.Context, record slog.Record) error {
	switch record.Message {
	case "command job dropped from memory", "job lifecycle action", "job lifecycle action refused", "job placement completed", "job deleted", "job deleted, references left":
	default:
		return nil
	}
	// These are real owner calls: both would deadlock if their mutex remained held.
	_, readErr := h.owner.ListWaiters(ctx, "principal", "other-operation")
	registerErr := h.service.RegisterDeleteGuard("fixture-reentry", func(context.Context, jobfiles.Job) error { return nil })
	h.mu.Lock()
	h.seen[record.Message]++
	h.err = errors.Join(h.err, readErr, registerErr)
	h.mu.Unlock()
	return nil
}

func TestCommandLifecycleReceiptsReenterOwners(t *testing.T) {
	probe := &lifecycleReentryHandler{seen: make(map[string]int)}
	logger := slog.New(probe)
	h, err := homes.Open(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	owner := NewStore(h, logger)
	svc := joblifecycle.New(h.Jobs, logger)
	probe.owner, probe.service = owner, svc
	if err = svc.Register(Kind, owner); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard(Kind, func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	target := seam.JobTarget{JobID: "command-job", JobAttemptID: "attempt"}
	// A real command job record always carries its receipt; manual archive now asks RefuseArchive, which
	// refuses a record without one as unreadable evidence.
	raw, err := json.Marshal(body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(target.JobID), Kind: Kind, State: jobfiles.StateDone, Body: raw}); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.active[target] = struct{}{}
	owner.outboxByJob[target] = "owed"
	owner.outbox["owed"] = &seam.JobResultOutboxRecord{ResultID: "owed"}
	owner.mu.Unlock()
	run := func(label string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: reentrant owner callback blocked", label)
		}
	}
	run("archive", func() error { return svc.Archive(string(target.JobID), "fixture") })
	owner.mu.Lock()
	_, active := owner.active[target]
	_, owed := owner.outbox["owed"]
	owner.mu.Unlock()
	if active || !owed {
		t.Fatalf("archive changed owner state incorrectly: active=%v owed=%v", active, owed)
	}
	run("delete", func() error { return svc.Delete(string(target.JobID), "fixture") })
	owner.mu.Lock()
	_, owed = owner.outbox["owed"]
	owner.mu.Unlock()
	if owed {
		t.Fatal("deleted owner retained its in-process outbox entry")
	}
	if err = svc.Archive("missing", "fixture"); err == nil {
		t.Fatal("missing job was archived")
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.err != nil || probe.seen["command job dropped from memory"] != 2 || probe.seen["job lifecycle action"] != 1 || probe.seen["job deleted, references left"] != 1 || probe.seen["job lifecycle action refused"] != 1 || probe.seen["job placement completed"] != 1 || probe.seen["job deleted"] != 1 {
		t.Fatal(fmt.Errorf("receipt/reentry mismatch: counts=%v error=%w", probe.seen, probe.err))
	}
}
