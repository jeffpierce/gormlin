package bridge

// Senior re-review of 3707bd181, low: a single or multi recall whose query
// embedding was cancelled answered ERR-PROTOCOL-UNQUALIFIED, because the recall
// service surfaces the caller's own context.Canceled
// (internal/palace/recall_failure.go) and this route asked only for a typed
// code. The route now preserves ERR-CANCELLED for both actions, the rule the
// semantic route already applied.
//
// Package-level proof only: the live witness is Stop during a recall from
// Admin › Memory › Memory Bank.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancellingRecall answers with the recall service's own cancellation shape:
// the page's zero value and the caller's context error, no seam.TypedError.
type cancellingRecall struct {
	single, many int
}

func (c *cancellingRecall) RecallSingle(context.Context, seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	c.single++
	return seam.PalaceRecallPage{}, context.Canceled
}

func (c *cancellingRecall) RecallMany(context.Context, seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	c.many++
	return seam.PalaceRecallPage{}, context.Canceled
}

func TestPalaceRecallPreservesCancellationForBothActions(t *testing.T) {
	for name, payload := range map[string]map[string]any{
		"single": {"action": PalaceRecallActionSingle, "database": "main", "query": "rollback"},
		"many":   {"action": PalaceRecallActionMany, "databases": []string{"main", "work"}, "query": "rollback"},
	} {
		t.Run(name, func(t *testing.T) {
			service := &cancellingRecall{}
			refusal := recallRefusal(t, sendRecall(t, recallDeps(t, service), payload))
			if refusal.Code != seam.CodeCancelled {
				t.Fatalf("refusal code = %q, want %q; the cancellation was read as a protocol fault", refusal.Code, seam.CodeCancelled)
			}
			if service.single+service.many != 1 {
				t.Fatalf("service calls = %d, want exactly one", service.single+service.many)
			}
		})
	}
}
