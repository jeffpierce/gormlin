package message

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The packaged crash demonstrated a retained native intent but no usage row.
// Only that crash stage is seeded here; inbox claim, dead-owner settlement,
// recovery classification and next-turn selection use production SQLite paths.
func TestInboxObserverCompactionIntentPreventsCrashReplayWithoutUsage(t *testing.T) {
	for _, stage := range []string{"none", seam.NativeCompactionPending, seam.NativeCompactionUnknown, seam.NativeCompactionConfirmed, seam.NativeCompactionRefused} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			f := newInboxObserver(t, tools.NewRegistry(), func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
				t.Error("recovery unexpectedly called provider")
				return inboxObserverComplete(), nil
			})
			f.a.Close()
			binding := testBinding()
			binding.ExecutionMode = seam.ExecutionModeNativeAgent
			itemID := seam.OpaqueID("compact-input-" + stage)
			if _, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: itemID, Content: seam.TextContent("/compact summarize"), Mode: "accumulate", FallbackBinding: &binding}); err != nil {
				t.Fatal(err)
			}
			identity := seam.HostProcessIdentity{MachineID: "controlled-compaction-crash", PID: 424242, CreationToken: "original-owner"}
			if err := f.store.RegisterEndpointProcess(ctx, f.coord.Endpoint, identity); err != nil {
				t.Fatal(err)
			}
			f.store.SetHostProcessObserver(func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
				return seam.HostProcessObservation{State: "dead", Reason: "controlled_compaction_crash", ObservedAt: time.Now().UTC()}
			})
			cmd := newTestCommand(f.coord.ConversationID, f.conversation.HeadID, f.conversation.Generation)
			cmd.ExecutionMode = seam.ExecutionModeNativeAgent
			cmd.Input, cmd.InboxItems = seam.TextContent("/compact summarize"), []seam.OpaqueID{itemID}
			cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.coord}
			operation := seam.OpaqueID("compaction-crash-operation")
			now := time.Now().UTC()
			accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation, TraceID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: now}, CommandID: cmd.CommandID, StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, State: seam.AcceptanceAccepted, SelectedBinding: binding, ReceiptID: seam.NewOpaqueID()}
			if err := f.store.BeginDispatch(ctx, cmd, accepted); err != nil {
				t.Fatal(err)
			}
			if err := f.store.MarkDispatchStarted(ctx, operation); err != nil {
				t.Fatal(err)
			}
			intent := seam.NativeContextCompactionIntent{Target: seam.ContextCheckpointTarget{OperationID: operation, ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration}, ReservedCheckpointID: "reserved-before-crash", CreatedAt: now}
			raw, _ := json.Marshal(intent)
			if stage != "none" {
				tx, err := f.ledger.BeginWrite(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = tx.Exec(ctx, `INSERT INTO conversation_native_context_compaction_intents(operation_id,conversation_id,head_id,generation,source_receipt_id,intent_json,state,cause_json,created_at,updated_at)
					VALUES(?,?,?,?,?,?,?,NULL,?,?)`, operation, cmd.ConversationID, cmd.ConversationHeadID, cmd.ExpectedConversationGeneration, "retained-source", string(raw), stage, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				if err = tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			endpoint, err := f.store.OpenEndpoint(ctx, "replacement-compaction-observer")
			if err != nil {
				t.Fatal(err)
			}
			f.store.SetCurrentEndpoint(endpoint)
			if err = f.store.RecoverInbox(ctx, cmd.ConversationID, nil); err != nil {
				t.Fatal(err)
			}
			items, err := f.store.ListInbox(ctx, f.coord)
			if err != nil || len(items) != 1 {
				t.Fatalf("retained inbox missing: %+v %v", items, err)
			}
			possibleEffect := stage != "none" && stage != seam.NativeCompactionRefused
			want := "pending"
			if possibleEffect {
				want = "failed"
			}
			if item := items[0]; item.ItemID != itemID || item.State != want || (possibleEffect && (item.OperationID != operation || item.Cause != "provider_handoff_uncertain")) {
				t.Fatalf("original item/owner or handoff result changed: %+v want=%s", item, want)
			}
			next, err := f.store.PrepareInboxStart(ctx, cmd.ConversationID)
			if err != nil || (possibleEffect && len(next) != 0) || (!possibleEffect && len(next) != 1) {
				t.Fatalf("unsafe replay selection: stage=%s next=%+v err=%v", stage, next, err)
			}
			read, err := f.ledger.BeginRead(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			var attempts, dispatches int
			if err = read.QueryRow(ctx, `SELECT COUNT(*) FROM usage_attempts WHERE operation_id=?`, operation).Scan(&attempts); err != nil {
				t.Fatal(err)
			}
			if err = read.QueryRow(ctx, `SELECT COUNT(*) FROM dispatch_intents WHERE conversation_id=?`, cmd.ConversationID).Scan(&dispatches); err != nil || attempts != 0 || dispatches != 1 {
				t.Fatalf("usage fabricated or second operation created: usage=%d dispatches=%d err=%v", attempts, dispatches, err)
			}
			if stage != "none" {
				var saved, state string
				if err = read.QueryRow(ctx, `SELECT intent_json,state FROM conversation_native_context_compaction_intents WHERE operation_id=?`, operation).Scan(&saved, &state); err != nil || saved != string(raw) || state != stage {
					t.Fatalf("original compaction evidence changed: state=%s err=%v", state, err)
				}
			}
			t.Logf("item=%s operation=%s compaction=%s recovered_state=%s usage_fabricated=false automatic_replay=false", itemID, operation, stage, want)
		})
	}
}
