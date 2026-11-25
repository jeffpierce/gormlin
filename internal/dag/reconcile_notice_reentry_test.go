package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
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
}

func (*reconcileLogProbe) Enabled(context.Context, slog.Level) bool { return true }
func (p *reconcileLogProbe) WithAttrs([]slog.Attr) slog.Handler     { return p }
func (p *reconcileLogProbe) WithGroup(string) slog.Handler          { return p }
func (p *reconcileLogProbe) Handle(_ context.Context, record slog.Record) error {
	if record.Message == "DAG reviewer hold prepared" && p.called.CompareAndSwap(false, true) {
		p.seen <- p.store.read("run", func(*runDoc) error { return nil })
	}
	return nil
}

// A prepared transition's diagnostic runs after the registry mutation returns,
// whether the run write succeeded or failed. With the jobs home closed,
// admission recovery cannot read the jobs authority, so nothing is prepared.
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
				if probe.called.Load() {
					t.Fatal("a transition was prepared with the jobs home closed")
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
