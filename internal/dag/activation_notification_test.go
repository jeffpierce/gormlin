package dag

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type activationReentry struct {
	store   *Store
	seen    chan error
	once    atomic.Bool
	message string
}

func (r *activationReentry) invoke() {
	if !r.once.CompareAndSwap(false, true) {
		return
	}
	_, err := r.store.stopRun(context.Background(), seam.DAGTaskCommand{RunID: "other", CommandID: "nested"})
	r.seen <- err
}

func (r *activationReentry) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicJobs {
		r.invoke()
	}
}
func (*activationReentry) Enabled(context.Context, slog.Level) bool { return true }
func (r *activationReentry) WithAttrs([]slog.Attr) slog.Handler     { return r }
func (r *activationReentry) WithGroup(string) slog.Handler          { return r }
func (r *activationReentry) Handle(_ context.Context, record slog.Record) error {
	if record.Message == r.message {
		r.invoke()
	}
	return nil
}

func TestDAGActivationNotificationsReenter(t *testing.T) {
	for _, action := range []string{"stop", "cancel"} {
		for _, observer := range []string{"sink", "logger"} {
			t.Run(action+"/"+observer, func(t *testing.T) {
				h, err := homes.Open(t.TempDir(), nil)
				if err != nil {
					t.Fatal(err)
				}
				s := &Store{homes: h, log: slog.Default()}
				makeRun := func(id seam.OpaqueID) *runDoc {
					return &runDoc{RunID: id, State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", State: "running", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "running"}}}}}
				}
				first, other := makeRun("first"), makeRun("other")
				if err = s.persist(first); err != nil {
					t.Fatal(err)
				}
				if err = s.persist(other); err != nil {
					t.Fatal(err)
				}
				s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"first": first, "other": other}}
				probe := &activationReentry{store: s, seen: make(chan error, 1)}
				if observer == "sink" {
					h.Jobs.SetStateChangeSink(probe)
				} else {
					probe.message = "DAG run Stop admitted"
					if action == "cancel" {
						probe.message = "DAG cancel requested"
					}
					s.log = slog.New(probe)
				}
				done := make(chan error, 1)
				go func() {
					var err error
					if action == "stop" {
						_, err = s.stopRun(context.Background(), seam.DAGTaskCommand{RunID: "first", CommandID: "outer"})
					} else {
						_, err = s.requestCancel(context.Background(), seam.DAGTaskCommand{RunID: "first", TaskID: "task", ExpectedAttemptID: "attempt", CommandID: "outer"})
					}
					done <- err
				}()
				select {
				case err := <-probe.seen:
					if err != nil {
						t.Fatalf("reentrant Stop: %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("observer blocked on the activation owner")
				}
				if err = <-done; err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestDAGActivationPreservesOriginalPanic(t *testing.T) {
	s := &Store{}
	var later bool
	func() {
		defer func() {
			if got := recover(); got != "original" || !later {
				t.Fatalf("panic=%v later=%v", got, later)
			}
		}()
		s.activation.Lock()
		notices := []func(){func() { panic("observer") }, func() { later = true }}
		defer s.releaseActivation(&notices)
		panic("original")
	}()
	if !s.activation.TryLock() {
		t.Fatal("activation owner remained locked")
	}
	s.activation.Unlock()
}
