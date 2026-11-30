package dag

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reviewerHoldFixture is a saved run whose only task is a reviewer that
// completed without a verdict: one Reconcile holds it (review_no_verdict).
func reviewerHoldFixture(t *testing.T) (*Store, *homes.Homes) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	h, err := openDAGTestHomesAtRoot(t, root, nil)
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
	return s, h
}
