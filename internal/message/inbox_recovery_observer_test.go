package message

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestInboxObserverPendingSurvivesAuthorityRestart(t *testing.T) {
	var calls atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls.Add(1)
		if req.Command.Input.Blocks[0].Text != "survive restart" {
			t.Error("pending restart content changed")
		}
		return inboxObserverComplete(), nil
	})
	binding := testBinding()
	item, err := f.store.SubmitInbox(context.Background(), seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "restart-pending", Content: seam.TextContent("survive restart"), Mode: "accumulate", FallbackBinding: &binding})
	if err != nil {
		t.Fatal(err)
	}
	f.a.Close()
	replacement := New(f.config)
	t.Cleanup(replacement.Close)
	before, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil || len(before) != 1 || before[0].State != "pending" {
		t.Fatalf("saved pending unavailable: %+v %v", before, err)
	}
	replacement.ResumeInbox(f.coord)
	waitTerminal(t, f.done)
	after, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil || after[0].State != "delivered" {
		t.Fatalf("restart delivery: %+v %v", after, err)
	}
	if calls.Load() != 1 {
		t.Errorf("restart dispatches=%d", calls.Load())
	}
	t.Logf("item=%s pending_before_restart=true new_authority_delivered=true provider_dispatches=%d operation=%s", item.ItemID, calls.Load(), after[0].OperationID)
}

func TestInboxObserverPreparingRecoveryNeverReplaysPossibleEffect(t *testing.T) {
	for _, stage := range []string{"no_effect", "possible_effect", "dispatch_observed"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			f := newInboxObserver(t, tools.NewRegistry(), func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
				t.Error("recovery unexpectedly called provider")
				return inboxObserverComplete(), nil
			})
			binding := testBinding()
			itemID := seam.OpaqueID("recovery-" + stage)
			if _, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: itemID, Content: seam.TextContent("retained restart input"), Mode: "accumulate", FallbackBinding: &binding}); err != nil {
				t.Fatal(err)
			}
			identity := seam.HostProcessIdentity{MachineID: "controlled-recovery-machine", PID: 424242, CreationToken: "controlled-start"}
			if err := f.store.RegisterEndpointProcess(ctx, f.coord.Endpoint, identity); err != nil {
				t.Fatal(err)
			}
			f.store.SetHostProcessObserver(func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
				return seam.HostProcessObservation{State: "dead", Reason: "controlled_observer_only", ObservedAt: time.Now().UTC()}
			})
			cmd := newTestCommand(f.coord.ConversationID, f.conversation.HeadID, f.conversation.Generation)
			cmd.Input = seam.TextContent("retained restart input")
			cmd.InboxItems = []seam.OpaqueID{itemID}
			cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.coord}
			operation := seam.NewOpaqueID()
			accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation, TraceID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: time.Now().UTC()}, CommandID: cmd.CommandID, StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, State: seam.AcceptanceAccepted, SelectedBinding: binding, ReceiptID: seam.NewOpaqueID()}
			if err := f.store.BeginDispatch(ctx, cmd, accepted); err != nil {
				t.Fatal(err)
			}
			attempt := seam.NewOpaqueID()
			attr := seam.UsageAttribution{AttemptID: attempt, OperationID: operation, TraceID: accepted.TraceID, CommandID: cmd.CommandID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration, StandingAgentID: cmd.StandingAgentID, DispatchOrdinal: 1, RequestedBinding: binding, SelectedBinding: binding, Metadata: f.config.UsageMetadata[testBindingID], CredentialReferenceID: "controlled-observer-only", CredentialGeneration: 1, ConfigRevision: seam.ConfigRevisionInt(1), AdmittedAt: time.Now().UTC()}
			if err := f.config.UsageStore.BeginAttempt(ctx, attr); err != nil {
				t.Fatal(err)
			}
			if err := f.store.BindInboxAttempt(ctx, []seam.OpaqueID{itemID}, operation, attempt); err != nil {
				t.Fatal(err)
			}
			if stage != "no_effect" {
				if err := f.config.UsageStore.MarkEffect(ctx, attempt, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "dispatch_observed" {
				if err := f.config.UsageStore.(seam.UsageDispatchWriter).MarkDispatched(ctx, attempt, time.Now().UTC()); err != nil {
					t.Fatal(err)
				}
			}
			recoveryEndpoint, err := f.store.OpenEndpoint(ctx, "controlled-replacement-observer")
			if err != nil {
				t.Fatal(err)
			}
			f.store.SetCurrentEndpoint(recoveryEndpoint)
			if err := f.store.RecoverInbox(ctx, f.coord.ConversationID, nil); err != nil {
				t.Fatal(err)
			}
			items, err := f.store.ListInbox(ctx, f.coord)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"no_effect": "pending", "possible_effect": "failed", "dispatch_observed": "delivered"}[stage]
			if len(items) != 1 || items[0].State != want {
				t.Fatalf("recovered state=%+v want %s", items, want)
			}
			t.Logf("item=%s interrupted_operation=%s delivery_attempt=%s observed_stage=%s recovered_state=%s provider_replay=false", itemID, operation, attempt, stage, items[0].State)
		})
	}
}
