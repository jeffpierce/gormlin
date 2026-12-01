package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDeliverHeldJobResultUsesOneOrdinaryInboxIdentity(t *testing.T) {
	ctx := context.Background()
	store, _, parent := rehomeFixture(t)
	record := seam.JobResultOutboxRecord{
		ResultID: "result",
		Result: seam.JobTerminalResult{
			SchemaVersion:   seam.JobTerminalResultSchema,
			Source:          seam.JobTarget{JobID: "job", JobAttemptID: "attempt"},
			SourceReceiptID: "source-receipt", WaiterID: "waiter",
			Parent: seam.JobParent{Conversation: parent}, Outcome: seam.JobSucceeded,
		},
		State: seam.JobResultHeld, ReasonCode: "job_result_delivery_unknown",
	}
	itemID := seam.OpaqueID("stable-held-result-item")
	first, err := store.DeliverHeldJobResult(ctx, record, itemID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.DeliverHeldJobResult(ctx, record, itemID)
	if err != nil {
		t.Fatal(err)
	}
	source := jobs.JobResultSourceRef(record.Result.Source.JobID)
	if first.ItemID != itemID || first.Origin != seam.InboxOriginWake || first.SourceRef != source ||
		first.Send == nil || first.Send.MessageID == "" || second.ItemID != first.ItemID ||
		second.Send == nil || second.Send.MessageID != first.Send.MessageID {
		t.Fatalf("manual delivery identities first=%+v second=%+v", first, second)
	}
}
