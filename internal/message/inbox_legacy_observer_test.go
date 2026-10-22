package message

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"sync/atomic"
	"testing"
	"time"
)

type legacySteerStage struct{ id, state, effect string }

// Seed the exact legacy durable command/attempt shapes after current code has
// admitted their real actor/operation. Only the provider and historical crash
// stage are controlled; adoption/usage/store/pump paths are production code.
func TestInboxObserverLegacySteerRestartDoesNotReplayPossibleEffect(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return seam.DispatchOutcome{}, ctx.Err()
			}
		} else {
			if len(req.Command.InboxItems) != 2 || req.Command.InboxItems[0] != "legacy-unhanded" || req.Command.InboxItems[1] != "legacy-reserved-noeffect" {
				t.Errorf("unsafe legacy replay batch: %+v", req.Command.InboxItems)
			}
		}
		return inboxObserverComplete(), inboxObserverText(sink, "controlled legacy reply")
	})
	ctx := context.Background()
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	actor := seam.LiveControlActor{PrincipalID: f.coord.Endpoint.PrincipalID, Endpoint: &f.coord.Endpoint}
	target, err := f.a.QueryLiveControl(ctx, actor, accepted.OperationID)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	stages := []legacySteerStage{{"legacy-unhanded", seam.LiveControlQueued, ""}, {"legacy-reserved-noeffect", seam.LiveControlEffectReserved, "none"}, {"legacy-reserved-possible", seam.LiveControlEffectReserved, "possible"}, {"legacy-reserved-dispatched", seam.LiveControlEffectReserved, "dispatched"}}
	for index, stage := range stages {
		seedLegacySteerStage(t, f, actor, target, index, stage)
	}
	close(release)
	waitTerminal(t, f.done)
	f.a.Close()
	reopened := conversation.NewStore(f.ledger, nil)
	endpoint, err := reopened.OpenEndpoint(ctx, "replacement-legacy-observer")
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.AdoptLegacyInbox(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if err := reopened.AdoptLegacyInbox(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	items, err := reopened.ListInbox(ctx, f.coord)
	if err != nil || len(items) != 4 {
		t.Fatalf("legacy reservations vanished or duplicated: %+v %v", items, err)
	}
	for _, item := range items {
		command, err := reopened.Load(ctx, actor, item.ItemID)
		if err != nil || command.Result == nil {
			t.Fatalf("adopted retained control unreadable: %+v %v", command, err)
		}
		want := map[string]string{"pending": seam.LiveControlQueued, "delivered": seam.LiveControlDelivered, "failed": seam.LiveControlUncertain}[item.State]
		if command.State != want || (item.State == "failed" && command.Result.NoEffect) || (item.State == "delivered" && !command.Result.RequestHandedOff) {
			t.Fatalf("retained control differs from adopted inbox: item=%+v command=%+v", item, command)
		}
	}
	for _, item := range items {
		if item.ItemID == "legacy-reserved-possible" && item.State == "pending" {
			t.Fatal("possible effect became replayable")
		}
	}
	config := f.config
	config.Store = reopened
	config.Journal = reopened
	config.LiveControls = reopened
	replacement := New(config)
	t.Cleanup(replacement.Close)
	if err := replacement.ResumePendingInbox(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, f.done)
	replacement.activeWG.Wait()
	items, err = reopened.ListInbox(ctx, f.coord)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		switch item.ItemID {
		case "legacy-reserved-possible":
			if item.State != "failed" {
				t.Fatalf("possible effect state=%s", item.State)
			}
			if _, err := reopened.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: f.coord, ItemID: item.ItemID, ExpectedRevision: item.Revision}, true); err != nil {
				t.Fatal(err)
			}
			command, err := reopened.Load(ctx, actor, item.ItemID)
			if err != nil || command.Result == nil || command.Result.NoEffect || command.State != seam.LiveControlUncertain {
				t.Fatalf("dismissal invented no-effect: %+v %v", command, err)
			}
		default:
			if item.State != "delivered" {
				t.Fatalf("known legacy state unresolved: %+v", item)
			}
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("provider replay count=%d", calls.Load())
	}
	t.Logf("original_operation=%s historical_controls=4 adoption_replays=2 new_provider_dispatches=1 safe_unhanded_inputs=2 possible_effect_replayed=false dispatched_input_replayed=false dismissal_preserves_uncertainty=true", accepted.OperationID)
}

func seedLegacySteerStage(t *testing.T, f *inboxObserverFixture, actor seam.LiveControlActor, target seam.LiveControlTarget, index int, stage legacySteerStage) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	command, err := f.store.Begin(ctx, seam.LiveControlBegin{CommandID: seam.OpaqueID(stage.id), Action: seam.LiveControlSteer, Actor: actor, Target: target, Text: stage.id})
	if err != nil {
		t.Fatal(err)
	}
	var attempt seam.OpaqueID
	if stage.effect != "" {
		attempt = seam.NewOpaqueID()
		attr := seam.UsageAttribution{AttemptID: attempt, OperationID: target.OperationID, TraceID: target.TraceID, CommandID: target.AcceptedCommandID, MessageID: target.MessageID, MessageGeneration: target.MessageGeneration, ConversationID: target.Conversation.ConversationID, HeadID: target.Conversation.HeadID, Generation: target.Conversation.Generation, StandingAgentID: target.Conversation.StandingAgentID, DispatchOrdinal: index + 2, RequestedBinding: target.Binding, SelectedBinding: target.Binding, Metadata: f.config.UsageMetadata[testBindingID], CredentialReferenceID: target.CredentialReferenceID, CredentialGeneration: target.CredentialGeneration, ConfigRevision: target.ConfigRevision, AdmittedAt: now}
		if err := f.config.UsageStore.BeginAttempt(ctx, attr); err != nil {
			t.Fatal(err)
		}
		if stage.effect != "none" {
			if err := f.config.UsageStore.MarkEffect(ctx, attempt, seam.UsageEffect{ObservedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		if stage.effect == "dispatched" {
			if err := f.config.UsageStore.(seam.UsageDispatchWriter).MarkDispatched(ctx, attempt, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	result := seam.LiveControlResult{State: stage.state, Target: target, SteerDelivery: &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, QueueSequence: uint64(index + 1), QueuedAt: now, SourceUsageAttemptID: target.UsageAttemptID, DeliveryUsageAttemptID: attempt}}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, "UPDATE live_control_commands SET state=?,queue_sequence=?,queued_at=?,delivery_usage_attempt_id=?,result_json=? WHERE command_id=?", stage.state, index+1, now.Format(time.RFC3339Nano), attempt, string(raw), command.CommandID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
