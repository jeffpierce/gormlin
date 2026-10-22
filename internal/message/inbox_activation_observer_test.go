package message

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"sync/atomic"
	"testing"
	"time"
)

// A real committed arrival occurs after the pump read but before its first
// BeginDispatch. The writer must make the same pump gather the complete batch.
func TestInboxObserverArrivalDuringAdmissionCoalescesBeforeEffect(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls, configReads atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls.Add(1)
		if len(req.Command.InboxBatch) != 3 || len(req.Command.InboxItems) != 3 || len(req.Command.Input.Blocks) != 3 {
			t.Errorf("partial accepted batch: %+v", req.Command)
		}
		return inboxObserverComplete(), inboxObserverText(sink, "one coalesced reply")
	})
	f.a.Close()
	config := f.config
	config.ReadAdmissionConfig = func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
		if configReads.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return seam.ConfigRevision{}, seam.GeneralSettings{}, ctx.Err()
			}
		}
		return seam.ConfigRevisionInt(1), seam.GeneralSettings{MaxTokens: 1024, ThinkingLevel: "high"}, nil
	}
	authority := New(config)
	t.Cleanup(authority.Close)
	ctx := context.Background()
	binding := testBinding()
	first, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "arrived-before-snapshot", Content: seam.TextContent("first"), Mode: "accumulate", FallbackBinding: &binding})
	if err != nil {
		t.Fatal(err)
	}
	if err := authority.ResumePendingInbox(ctx, f.coord.Endpoint); err != nil {
		t.Fatal(err)
	}
	awaitInboxSignal(t, entered)
	second, err := authority.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "arrived-during-admission", Content: seam.TextContent("second"), Mode: "accumulate", FallbackBinding: &binding})
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	third, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "arrived-after-second", Content: seam.TextContent("third"), Mode: "accumulate", FallbackBinding: &binding})
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	if calls.Load() != 0 || first.State != "pending" || second.State != "pending" || third.State != "pending" {
		t.Fatal("arrival was claimed or dispatched during blocked admission")
	}
	close(release)
	waitTerminal(t, f.done)
	authority.activeWG.Wait()
	items, err := f.store.ListInbox(ctx, f.coord)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("durable input count=%d", len(items))
	}
	operation := items[0].OperationID
	for index, item := range items {
		if item.State != "delivered" || item.OperationID != operation || item.ArrivalSequence != int64(index+1) {
			t.Fatalf("arrival outcome: %+v", items)
		}
	}
	if calls.Load() != 1 || configReads.Load() < 2 {
		t.Fatalf("dispatches=%d admission_reads=%d", calls.Load(), configReads.Load())
	}
	transcript, err := f.store.LoadTranscript(ctx, f.coord.ConversationID)
	if err != nil || len(transcript.Entries) != 1 || len(transcript.Entries[0].InboxItems) != 3 {
		t.Fatalf("accepted source batch did not survive hydration: %+v %v", transcript, err)
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var acceptedJSON string
	err = read.QueryRow(ctx, "SELECT accepted_json FROM dispatch_intents WHERE operation_id=?", operation).Scan(&acceptedJSON)
	read.Close()
	if err != nil {
		t.Fatal(err)
	}
	var accepted seam.Accepted
	if err := json.Unmarshal([]byte(acceptedJSON), &accepted); err != nil || len(accepted.InboxItems) != 3 || accepted.InboxItems[0].ItemID != first.ItemID || accepted.InboxItems[1].ItemID != second.ItemID || accepted.InboxItems[2].ItemID != third.ItemID {
		t.Fatalf("actual saved acceptance lost item links: %+v %v", accepted, err)
	}
	t.Logf("operation=%s atomic_arrivals=3 admission_snapshots=%d provider_dispatches=%d durable_turns=1 accepted_item_links=3 hydrated_item_links=%d no_busy_refusal=true", operation, configReads.Load(), calls.Load(), len(transcript.Entries[0].InboxItems))
}

// An unreadable legacy reference is preserved/reported. Already-valid durable
// input continues through the common activation path instead of being starved.
func TestInboxObserverLegacyAdoptionFailureDoesNotBlockCurrentInput(t *testing.T) {
	var calls atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls.Add(1)
		return inboxObserverComplete(), inboxObserverText(sink, "valid current input completed")
	})
	ctx := context.Background()
	binding := testBinding()
	if _, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "valid-current-input", Content: seam.TextContent("current input"), Mode: "accumulate", FallbackBinding: &binding}); err != nil {
		t.Fatal(err)
	}
	// A historical queue reference whose accepted operation is unavailable.
	// Keep the broken row: this observation does not repair or discard it.
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO live_control_commands(command_id,receipt_id,control_operation_id,control_trace_id,principal_id,action,text,request_digest,actor_json,target_json,operation_id,usage_attempt_id,state,created_at,updated_at,queue_sequence)
    VALUES('missing-old-reference','missing-old-receipt','missing-old-control','missing-old-trace',?,'steer','retained old input','historical-fixture','{}','{}','missing-old-operation','','queued',?,?,1)`, f.coord.Endpoint.PrincipalID, stamp, stamp)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.a.ResumePendingInbox(ctx, f.coord.Endpoint); err == nil {
		t.Fatal("legacy integrity failure was hidden")
	}
	waitTerminal(t, f.done)
	f.a.activeWG.Wait()
	items, err := f.store.ListInbox(ctx, f.coord)
	if err != nil || len(items) != 1 || items[0].State != "delivered" || calls.Load() != 1 {
		t.Fatalf("known current input blocked by legacy failure: %+v dispatches=%d %v", items, calls.Load(), err)
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var state string
	err = read.QueryRow(ctx, "SELECT state FROM live_control_commands WHERE command_id='missing-old-reference'").Scan(&state)
	read.Close()
	if err != nil || state != "queued" {
		t.Fatalf("bad historical reference discarded or mutated: %s %v", state, err)
	}
	t.Logf("operation=%s legacy_adoption_error=reported broken_legacy_row=preserved valid_current_input=delivered provider_dispatches=1", items[0].OperationID)
}
