package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reconcileLogProbe struct {
	store  *Store
	called atomic.Bool
	seen   chan error
	mu     sync.Mutex
	events []slog.Record
}

func (*reconcileLogProbe) Enabled(context.Context, slog.Level) bool { return true }
func (p *reconcileLogProbe) WithAttrs([]slog.Attr) slog.Handler     { return p }
func (p *reconcileLogProbe) WithGroup(string) slog.Handler          { return p }
func (p *reconcileLogProbe) Handle(_ context.Context, record slog.Record) error {
	name := recordName(record)
	if name != unitTransition && name != unitReconcile {
		return nil
	}
	p.mu.Lock()
	p.events = append(p.events, record.Clone())
	p.mu.Unlock()
	if p.called.CompareAndSwap(false, true) {
		p.seen <- p.store.read("run", func(*runDoc) error { return nil })
	}
	return nil
}

// Reconcile's events are written after the registry mutation returns, and a
// transition's event only when the run write saved it: a refused write leaves
// no event claiming the hold, and the pass's own event fails with the unsaved
// change counted. With the jobs home closed, admission recovery cannot read
// the jobs authority, so nothing is prepared.
func TestReconcileDiagnosticReentersAfterMutation(t *testing.T) {
	for _, mode := range []string{"saved", "write_error", "jobs_closed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			h, err := homes.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "transcripts")
			files, err := conversation.NewTranscriptFiles(path)
			if err != nil {
				t.Fatal(err)
			}
			stamp := time.Now().UTC()
			if err = files.AppendFact(ctx, "parent", "root", conversation.ConversationRoot{StandingAgentID: "agent", CreatedAt: stamp}); err != nil {
				t.Fatal(err)
			}
			if err = files.AppendFact(ctx, "parent", "head", conversation.Head{ConversationID: "parent", HeadID: "head", CommittedAt: stamp}); err != nil {
				t.Fatal(err)
			}
			c := conversation.NewStore(h, nil)
			if err = c.EnableTranscriptFiles(path); err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, conversations: c, lifetime: ctx, log: slog.Default()}
			task := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Reviews: "work"}, State: "running", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed"}}}
			run := &runDoc{RunID: "run", Principal: "principal", Parent: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "head"}, State: "running", CreatedAt: now(), Tasks: []*taskDoc{task}}
			if err = s.persist(run); err != nil {
				t.Fatal(err)
			}
			s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
			probe := &reconcileLogProbe{store: s, seen: make(chan error, 1)}
			s.log = slog.New(probe)
			switch mode {
			case "write_error":
				// An unreadable retained envelope refuses the run write after
				// the hold was prepared, before the writer is entered.
				name, err := h.Files.Path("jobs/dag/run.json")
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(name, filepath.Join(t.TempDir(), "saved-run.json")); err != nil {
					t.Fatal(err)
				}
				if err = os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			case "jobs_closed":
				if err = h.Jobs.Close(); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan error, 1)
			go func() { done <- s.Reconcile(ctx, "run") }()
			if mode == "jobs_closed" {
				if err = <-done; !errors.Is(err, jobfiles.ErrStoreClosed) {
					t.Fatalf("closed jobs home was not refused at admission recovery: %v", err)
				}
				for _, e := range probe.events {
					if recordName(e) == unitTransition {
						t.Fatal("a transition was written with the jobs home closed")
					}
				}
			} else {
				select {
				case e := <-probe.seen:
					if e != nil {
						t.Fatalf("nested read: %v", e)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("diagnostic blocked on registry")
				}
				err = <-done
				if mode == "saved" && err != nil {
					t.Fatalf("saved reconcile failed: %v", err)
				}
				var write *runWriteDispositionError
				if mode == "write_error" && (!errors.As(err, &write) || write.RunID != "run" || write.AttemptedHere) {
					t.Fatalf("refused run write was not reported as a write that never entered the writer: %#v", err)
				}
				checkReconcileEvents(t, mode, probe.events)
			}
			if err = s.read("run", func(saved *runDoc) error {
				want := "running"
				if mode == "saved" {
					want = "held"
				}
				if got := saved.task("reviewer").State; got != want {
					t.Fatalf("task state=%s want=%s", got, want)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func checkReconcileEvents(t *testing.T, mode string, events []slog.Record) {
	t.Helper()
	var transitions, passes []slog.Record
	for _, e := range events {
		if recordName(e) == unitTransition {
			transitions = append(transitions, e)
		} else {
			passes = append(passes, e)
		}
	}
	if len(passes) != 1 {
		t.Fatalf("reconcile pass events=%d want 1", len(passes))
	}
	pass := passes[0]
	switch mode {
	case "saved":
		if len(transitions) != 1 {
			t.Fatalf("transition events=%d want 1", len(transitions))
		}
		tr := transitions[0]
		if unitAttr(tr, "transition") != "reviewer_hold" || unitAttr(tr, seam.KeyOutcome) != "held" ||
			unitAttr(tr, seam.KeyEffectState) != "committed" || unitAttr(tr, seam.KeyParentUnitID) != unitAttr(pass, seam.KeyUnitID) ||
			unitAttr(tr, seam.KeyTraceID) != unitAttr(pass, seam.KeyTraceID) {
			t.Fatalf("saved hold event is not a committed held child of the pass: %v", tr)
		}
		// A reviewer without a verdict holds for the operator and posts no
		// wake, so its event is operator-actionable: WARN whatever the floor.
		if tr.Level != slog.LevelWarn || unitAttr(tr, "operator_actionable") != "true" {
			t.Fatalf("no-verdict hold is not operator-actionable at WARN: level=%v %v", tr.Level, tr)
		}
		if unitAttr(pass, seam.KeyOutcome) != "completed" || unitAttr(pass, seam.KeyEffectState) != "committed" {
			t.Fatalf("saved pass event: %v", pass)
		}
	case "write_error":
		if len(transitions) != 0 {
			t.Fatalf("a refused write still wrote %d transition events", len(transitions))
		}
		if unitAttr(pass, seam.KeyOutcome) != "failed" || unitAttr(pass, seam.KeyEffectState) != "none" ||
			unitAttr(pass, "transitions_unsaved") != "1" || pass.Level != slog.LevelError {
			t.Fatalf("refused-write pass event: %v", pass)
		}
	}
}
