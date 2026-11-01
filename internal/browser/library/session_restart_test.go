package library_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A new Store over the same data root returns the closed tabs, answer
// references and close fences the previous run saved.
func TestSessionSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	p, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s := library.NewStore(h, p)
	if _, err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.BeginTabPersistence()
	now := time.Now().UTC()
	ans := seam.BrowserAnswerReference{ID: "a1", TabID: "t1", ConversationID: "c", RequestID: "r", OperationID: "o",
		ObservedURL: "https://a.example", State: "completed", CreatedAt: now, UpdatedAt: now}
	snap := library.Snapshot{Tabs: []seam.BrowserTab{{ID: "t1", URL: "https://a.example", Title: "A"}},
		Closed: []seam.BrowserTab{{ID: "t0", URL: "https://b.example", Title: "B"}}, ActiveID: "t1",
		Answers: []seam.BrowserAnswerReference{ans}, ClosedAnswers: []string{"a0"}}
	if err := s.SaveSession(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	got, err := library.NewStore(h, p).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Closed) != 1 || got.Closed[0].ID != "t0" || len(got.Answers) != 1 || got.Answers[0].ID != "a1" ||
		len(got.ClosedAnswers) != 1 || got.ClosedAnswers[0] != "a0" {
		t.Fatalf("session not restored: %+v", got)
	}
}
