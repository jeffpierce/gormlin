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

type admissionReentryProbe struct {
	store         *Store
	once          atomic.Bool
	seen          chan error
	message       string
	enabledLocked atomic.Bool
}

func (p *admissionReentryProbe) invoke() {
	if !p.once.CompareAndSwap(false, true) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := p.store.admitTask(ctx, nil, "missing", "task", false)
	p.seen <- err
}
func (p *admissionReentryProbe) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicJobs {
		p.invoke()
	}
}
func (p *admissionReentryProbe) Enabled(context.Context, slog.Level) bool {
	if !p.store.admit.TryLock() {
		p.enabledLocked.Store(true)
	} else {
		p.store.admit.Unlock()
	}
	return true
}
func (p *admissionReentryProbe) WithAttrs([]slog.Attr) slog.Handler { return p }
func (p *admissionReentryProbe) WithGroup(string) slog.Handler      { return p }
func (p *admissionReentryProbe) Handle(_ context.Context, r slog.Record) error {
	if r.Message == p.message {
		p.invoke()
	}
	return nil
}

func TestAdmissionRulingNotificationsReenter(t *testing.T) {
	for _, observer := range []string{"sink", "logger", "error_logger"} {
		t.Run(observer, func(t *testing.T) {
			h, err := homes.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, log: slog.Default()}
			task := &taskDoc{ID: "task", Key: "review", Spec: seam.DAGTaskSpec{Key: "review", Reviews: "work"}, State: "held", Reason: "review_no_verdict", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed"}}}
			run := &runDoc{RunID: "run", State: "held", CreatedAt: now(), Tasks: []*taskDoc{task}}
			if err = s.persist(run); err != nil {
				t.Fatal(err)
			}
			s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
			probe := &admissionReentryProbe{store: s, seen: make(chan error, 1), message: "DAG review hold ruled"}
			if observer == "sink" {
				h.Jobs.SetStateChangeSink(probe)
			} else {
				if observer == "error_logger" {
					probe.message = "dag run write failed"
					if err = h.Jobs.Close(); err != nil {
						t.Fatal(err)
					}
				}
				s.log = slog.New(probe)
			}
			done := make(chan error, 1)
			go func() {
				_, err := s.reviewHoldControl(context.Background(), seam.DAGTaskCommand{CommandID: "command", RunID: "run", TaskID: "task", ExpectedAttemptID: "attempt", Action: seam.DAGActionCancelTask})
				done <- err
			}()
			select {
			case nested := <-probe.seen:
				if nested == nil || nested == context.DeadlineExceeded {
					t.Fatalf("nested admission: %v", nested)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("observer did not reenter admission")
			}
			err = <-done
			if observer == "error_logger" && err == nil {
				t.Fatal("failed write returned success")
			}
			if observer != "error_logger" && err != nil {
				t.Fatal(err)
			}
			if probe.enabledLocked.Load() {
				t.Fatal("logger Enabled ran under admission")
			}
			if err = s.read("run", func(r *runDoc) error {
				want := "cancelled"
				if observer == "error_logger" {
					want = "held"
				}
				if r.task("task").State != want {
					t.Fatal("ruling not retained")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAdmissionNoticesPreservePanicAndLaterEvents(t *testing.T) {
	s := &Store{}
	var later bool
	func() {
		defer func() {
			if got := recover(); got != "original" || !later {
				t.Fatalf("panic=%v later=%v", got, later)
			}
		}()
		s.admit.Lock()
		ctx, batch := beginAdmissionNotices(context.Background())
		defer releaseAdmission(s.admit.Unlock, batch)
		queueAdmissionNotice(ctx, func() { panic("observer") })
		queueAdmissionNotice(ctx, func() { later = true })
		panic("original")
	}()
	if !s.admit.TryLock() {
		t.Fatal("admission owner remained locked")
	}
	s.admit.Unlock()
}

func TestRetryAndReviewFailureNoticesReenterAdmission(t *testing.T) {
	for _, path := range []string{"retry", "review", "recovery"} {
		t.Run(path, func(t *testing.T) {
			h, err := homes.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, lifetime: context.Background()}
			probe := &admissionReentryProbe{store: s, seen: make(chan error, 1), message: "dag runs loaded"}
			if path == "review" {
				probe.message = "DAG review steps not read"
			}
			s.log = slog.New(probe)
			done := make(chan error, 1)
			go func() {
				if path == "retry" {
					_, err := s.retryAttempt(context.Background(), seam.DAGTaskCommand{RunID: "missing"})
					done <- err
					return
				}
				if path == "recovery" {
					done <- s.RecoverAdmissions(context.Background(), "missing")
					return
				}
				s.advanceReviews(context.Background(), nil, "missing")
				done <- nil
			}()
			select {
			case nested := <-probe.seen:
				if nested == nil || nested == context.DeadlineExceeded {
					t.Fatalf("nested admission: %v", nested)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("failure diagnostic did not reenter admission")
			}
			if err = <-done; (path == "retry" || path == "recovery") && err == nil {
				t.Fatal("missing run returned success")
			} else if path == "review" && err != nil {
				t.Fatal(err)
			}
			if probe.enabledLocked.Load() {
				t.Fatal("logger Enabled ran under admission")
			}
		})
	}
}
