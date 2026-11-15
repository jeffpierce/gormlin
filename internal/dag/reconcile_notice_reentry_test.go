package dag

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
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

func TestReconcileDiagnosticReentersAfterMutation(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "saved", true: "write_error"}[failWrite], func(t *testing.T) {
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
			if failWrite {
				if err = h.Jobs.Close(); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan error, 1)
			go func() { done <- s.Reconcile(ctx, "run") }()
			select {
			case e := <-probe.seen:
				if e != nil {
					t.Fatalf("nested read: %v", e)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("diagnostic blocked on registry")
			}
			if err = <-done; failWrite == (err == nil) {
				t.Fatalf("write failure=%v result=%v", failWrite, err)
			}
			if err = s.read("run", func(saved *runDoc) error {
				want := "held"
				if failWrite {
					want = "running"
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
