package dag

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCommittedReviewRejectQueuesOneHoldNotice(t *testing.T) {
	ctx := context.Background()
	s, run, task, _ := taskStore("", "a", "b")
	root := t.TempDir()
	var err error
	s.homes, err = homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.lifetime = ctx
	endpoint := setupReplayControlFixture(t, s)
	if err := s.conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	main, err := s.conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run.Parent, run.Principal = main.Target, string(endpoint.PrincipalID)
	run.CallerOperationID, run.CallerToolCallID = "submit", "call"
	run.Title, run.State, run.CreatedAt = "Example", "running", now()
	task.Key, task.State, task.Current, task.Binding = "build", "completed", "build-attempt", dagSelection{}
	task.Attempts = []*attemptDoc{{ID: task.Current, Ordinal: 1, State: "completed"}}
	reviewer := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Reviews: task.Key},
		State: "completed", Current: "review-attempt", Attempts: []*attemptDoc{{ID: "review-attempt", State: "completed",
			Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs evidence", ReviewedTaskID: task.ID, ReviewedAttemptID: task.Current}}}}
	run.Tasks = []*taskDoc{task, reviewer}
	if err := s.insert(run); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.commitReconciled(ctx, run.RunID, nil); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.conversations.PrepareInboxStart(ctx, main.Target.ConversationID)
	if err != nil || len(items) != 1 || items[0].DAGHold == nil {
		t.Fatalf("want one hold notice in Main, got %+v, %v", items, err)
	}
	hold := items[0].DAGHold
	if hold.HoldID != reviewer.Current || hold.TaskID != task.ID || hold.Generation != 1 {
		t.Fatalf("wrong hold: %+v", hold)
	}
	text := items[0].Content.Blocks[0].Text
	for _, want := range []string{"review_rejected_pinned_model", "needs evidence", "accept_anyway", "cancel_task", "retry_at"} {
		if !strings.Contains(text, want) {
			t.Errorf("hold notice missing %q: %s", want, text)
		}
	}
}
