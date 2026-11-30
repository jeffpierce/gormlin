package dag

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lifecycleReentryHandler struct {
	store        *Store
	svc          *joblifecycle.Service
	seen         chan string
	allowRetired bool
	count        int
}

func (*lifecycleReentryHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *lifecycleReentryHandler) WithAttrs([]slog.Attr) slog.Handler     { return h }
func (h *lifecycleReentryHandler) WithGroup(string) slog.Handler          { return h }
func (h *lifecycleReentryHandler) Handle(_ context.Context, record slog.Record) error {
	if record.Message != "dag run dropped from registry" && record.Message != "dag run restored to registry" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finish, err := h.store.homes.Jobs.BeginOwnerOperation(ctx, "run")
	if finish != nil {
		finish()
	}
	if h.allowRetired && err == nil {
		err = fmt.Errorf("deleted owner was admitted")
	}
	if h.allowRetired && err != nil && strings.Contains(err.Error(), "was deleted") {
		// Deletion retires the exact ID; reentry still must not block.
		err = nil
	}
	if err == nil {
		h.count++
		err = h.svc.Register(fmt.Sprintf("reentry-%d", h.count), joblifecycle.Uncached{})
	}
	state := "missing"
	if readErr := h.store.read("run", func(r *runDoc) error { state = r.State; return nil }); readErr != nil && record.Message == "dag run restored to registry" {
		err = readErr
	}
	if err != nil {
		state = fmt.Sprintf("error: %v", err)
	}
	h.seen <- state
	return nil
}

func TestDAGLifecycleDiagnosticsReenterAfterPlacement(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "completed", CreatedAt: now()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	svc := joblifecycle.New(h.Jobs, nil)
	if err = svc.Register(kindDAG, s); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard(kindDAG, func(_ context.Context, job jobfiles.Job) error {
		if job.ID != "run" || job.State != jobfiles.StateDone {
			return fmt.Errorf("unexpected synthetic delete target")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	handler := &lifecycleReentryHandler{store: s, svc: svc, seen: make(chan string, 2)}
	s.log = slog.New(handler)
	for _, action := range []struct {
		name string
		run  func() error
		want string
	}{
		{"archive", func() error { return svc.Archive("run", "fixture") }, "missing"},
		{"unarchive", func() error { return svc.Unarchive("run", "fixture") }, "completed"},
		{"delete", func() error { return svc.Delete("run", "fixture") }, "missing"},
	} {
		handler.allowRetired = action.name == "delete"
		done := make(chan error, 1)
		go func() { done <- action.run() }()
		select {
		case got := <-handler.seen:
			if got != action.want {
				t.Fatalf("%s diagnostic observed %q, want %q", action.name, got, action.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s diagnostic could not reenter its owners", action.name)
		}
		if err = <-done; err != nil {
			t.Fatalf("%s: %v", action.name, err)
		}
	}
}
