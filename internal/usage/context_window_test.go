package usage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLatestConversationAttemptSkipsCompactionOnlyForContextMeasurement(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "usage.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)
	base := time.Now().UTC()
	for _, attempt := range []struct {
		id, purpose string
		at          time.Time
	}{
		{"conversation-request", "", base},
		{"internal-summary", "context_compaction", base.Add(time.Second)},
	} {
		if err := store.BeginAttempt(ctx, seam.UsageAttribution{
			Purpose: attempt.purpose, AttemptID: seam.OpaqueID(attempt.id), OperationID: seam.OpaqueID(attempt.id + "-op"),
			ConversationID: "conversation", SelectedBinding: seam.BindingCoordinate{AccountID: "account"},
			Metadata:   seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "lane", IntendedClass: "subscription"},
			AdmittedAt: attempt.at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.LatestConversationAttempt(ctx, "conversation")
	if err != nil || got == nil || got.Attribution.AttemptID != "conversation-request" {
		t.Fatalf("context measurement selected internal summary attempt: view=%+v err=%v", got, err)
	}
}

func TestContextViewKeepsLastObservationIDPairedWhenLateEvidenceIsNotPromoted(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "usage.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)
	started := time.Now().UTC()
	const attemptID = seam.OpaqueID("native-attempt")
	session := &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}
	if err := store.BeginAttempt(ctx, seam.UsageAttribution{AttemptID: attemptID, OperationID: "op",
		ConversationID: "conversation", SelectedBinding: seam.BindingCoordinate{AccountID: "account"},
		Metadata:   seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "lane", IntendedClass: "subscription"},
		AdmittedAt: started}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkEffect(ctx, attemptID, seam.UsageEffect{ProviderSession: session, ObservedAt: started}); err != nil {
		t.Fatal(err)
	}
	input := int64(100)
	observation := seam.UsageObservation{Source: "codex.app-server.thread/tokenUsage/updated", Scope: "thread_cumulative",
		ProviderSession: session, ObservedAt: started.Add(time.Second), Complete: true,
		Counters: seam.UsageCounters{InputTokens: &input}, Last: &seam.UsageCounters{InputTokens: &input},
		RawFacts: json.RawMessage(`{"model_context_window":1000}`)}
	if err := store.Observe(ctx, attemptID, observation); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishAttempt(ctx, attemptID, seam.UsageAttemptResult{Outcome: "completed", FinishedAt: started.Add(2 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	// Simulate a projection written before last_observation_id was added.
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	legacyView, err := loadView(ctx, tx, attemptID)
	if err == nil {
		legacyView.LastObservationID = ""
		err = saveView(ctx, tx, legacyView)
	}
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	older := observation
	older.ObservedAt = started
	older.Complete = false
	if err := store.ObserveLate(ctx, attemptID, older); err != nil {
		t.Fatal(err)
	}
	view, err := store.LatestConversationAttempt(ctx, "conversation")
	if err != nil || view == nil {
		t.Fatalf("read context view: view=%+v err=%v", view, err)
	}
	if view.LastObservationID == "" || view.LastObservationID != view.FirstEvidenceID || view.LatestEvidenceID == view.LastObservationID {
		t.Fatalf("late unpromoted event displaced last observation identity: latest=%q last=%q first=%q",
			view.LatestEvidenceID, view.LastObservationID, view.FirstEvidenceID)
	}
}
