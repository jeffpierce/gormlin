package dag

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type cancelResponseProbe struct {
	store *Store
	seen  chan error
	once  atomic.Bool
	logs  atomic.Int32
}

func (p *cancelResponseProbe) invoke() {
	if !p.once.CompareAndSwap(false, true) {
		return
	}
	err := p.store.RecordCancelResponse(context.Background(), "run", "attempt", "command", string(seam.CancelEffectUnobserved))
	p.seen <- err
}
func (p *cancelResponseProbe) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicJobs {
		p.invoke()
	}
}
func (*cancelResponseProbe) Enabled(context.Context, slog.Level) bool { return true }
func (p *cancelResponseProbe) WithAttrs([]slog.Attr) slog.Handler     { return p }
func (p *cancelResponseProbe) WithGroup(string) slog.Handler          { return p }
func (p *cancelResponseProbe) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "DAG cancel response recorded" {
		p.logs.Add(1)
		p.invoke()
	}
	return nil
}

func TestCancelResponseDiagnosticsReenter(t *testing.T) {
	for _, observer := range []string{"sink", "logger"} {
		t.Run(observer, func(t *testing.T) {
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, log: slog.Default()}
			run := &runDoc{RunID: "run", State: "running", CreatedAt: now(),
				Tasks:   []*taskDoc{{ID: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "running"}}}},
				Cancels: []*cancelDoc{{CommandID: "command", AttemptID: "attempt", WorkOriginID: "origin"}}}
			if err = s.persist(run); err != nil {
				t.Fatal(err)
			}
			s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
			probe := &cancelResponseProbe{store: s, seen: make(chan error, 1)}
			if observer == "sink" {
				h.Jobs.SetStateChangeSink(probe)
			} else {
				s.log = slog.New(probe)
			}
			done := make(chan error, 1)
			go func() {
				done <- s.RecordCancelResponse(context.Background(), "run", "attempt", "command", string(seam.CancelEffectUnobserved))
			}()
			select {
			case err = <-probe.seen:
				if err != nil {
					t.Fatalf("reentrant record: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("observer blocked on the DAG owner")
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			pending, err := s.PendingCancels(context.Background(), "run")
			if err != nil || len(pending) != 0 {
				t.Fatalf("pending=%v err=%v", pending, err)
			}
			if observer == "logger" && probe.logs.Load() != 1 {
				t.Fatalf("success log count=%d", probe.logs.Load())
			}
		})
	}
}
