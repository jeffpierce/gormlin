package alerts

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A delivery recorded before a restart keeps its state after one; a Discord
// notice still pending becomes interrupted; a recorded event with no line is
// the only one skipped at startup.
func TestDeliveryStateSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := NewStore(h, nil)
	budget := seam.AlertEvent{ID: "session-budget:c1:80", EventKind: seam.AlertSessionBudget}
	held := seam.AlertEvent{ID: "hold:j1", EventKind: seam.AlertTaskHolding}
	if err := first.RecordDelivery(ctx, budget, seam.AlertOSToast, "delivered", ""); err != nil {
		t.Fatal(err)
	}
	if err := first.RecordDelivery(ctx, held, seam.AlertDiscord, "pending", "gateway not ready"); err != nil {
		t.Fatal(err)
	}
	second := NewStore(h, nil)
	second.loadDeliveryLog()
	if st, ok, _ := second.DeliveryState(ctx, budget.ID, seam.AlertOSToast); !ok || st != "delivered" {
		t.Fatalf("toast state after restart = %q, %v", st, ok)
	}
	if st, ok, _ := second.DeliveryState(ctx, held.ID, seam.AlertDiscord); !ok || st != "interrupted" {
		t.Fatalf("discord state after restart = %q, %v", st, ok)
	}
	third := NewStore(h, nil)
	third.loadDeliveryLog()
	if st, _, _ := third.DeliveryState(ctx, held.ID, seam.AlertDiscord); st != "interrupted" {
		t.Fatalf("interrupted state was not durable: %q", st)
	}
}
