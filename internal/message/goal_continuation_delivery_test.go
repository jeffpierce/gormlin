package message

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalContinuationDeliveredToProvider(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := conversation.NewStore(h, nil)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "goal-continuation-test-host")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, Title: "Goal continuation",
	})
	if err != nil {
		t.Fatal(err)
	}
	coord := created.Conversation
	runtime := goalruntime.New(goals.NewStore(h, goalruntime.NewTargetResolver(store), nil), nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, DirectHumanRequest: true}
	goal, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &seam.GoalSpec{
		Objective: "Verify the release", Target: seam.GoalTarget{StandingAgentID: coord.StandingAgentID, Original: coord},
		Steps: []seam.GoalStep{{Text: "Review the build log", Status: seam.GoalStepInProgress}, {Text: "Record the result", Status: seam.GoalStepPending}},
	}}, caller)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "progress", Action: seam.GoalProgressAction,
		GoalID: goal.GoalID, GoalRevision: goal.Revision, Progress: &seam.GoalProgress{Summary: "The build finished."}}, caller)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runtime.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, GoalRevision: progress.Revision, BoundaryOperationID: "parked-turn",
		OutstandingChildWork: []seam.OpaqueID{"job"}, ObservedAt: time.Now().Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	requests := make(chan seam.DispatchRequest, 1)
	choice, providers := continuationTestProvider(t, ctx, requests)
	started, err := runtime.CheckInOnParkedGoals(ctx, ctx, store, time.Hour, func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		return choice, 1, nil
	})
	if err != nil || started != 1 {
		t.Fatalf("check-in started %d turns: %v", started, err)
	}
	metadata := seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: string(choice.BillingLaneID), IntendedClass: providerconfig.BillingMeteredAPI}
	terminal := make(chan seam.OpaqueID, 1)
	a := New(Config{Runtime: providers, Store: store, Journal: store, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return choice, metadata, nil
		},
		GoalExecutions: runtime, GoalContinuations: runtime, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	t.Cleanup(a.Close)
	if err := a.ResumePendingInbox(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-requests:
		var message, control string
		for _, block := range req.CurrentPromptInput().Blocks {
			if block.HostGoalControlMetadata {
				control = block.Text
			} else if strings.HasPrefix(block.Text, "Goal objective:") {
				message = block.Text
			}
		}
		t.Logf("Delivered continuation:\n%s\n%s", message, control)
		for _, want := range []string{
			"Goal objective: Verify the release",
			"Why this turn started: Goal check-in after being idle.",
			"In progress:\n- Review the build log",
			"Next pending steps:\n- Record the result",
			"Latest progress (" + progress.CreatedAt.UTC().Format(time.RFC3339) + "): The build finished.",
			"Read the current goal",
		} {
			if !strings.Contains(message, want) {
				t.Errorf("delivered continuation is missing %q", want)
			}
		}
		events := req.HostGoalControlEvents
		if len(events) != 1 || events[0].Kind != seam.GoalControlAutomaticContinuation || events[0].GoalID != goal.GoalID ||
			events[0].GoalRevision != progress.Revision || events[0].Admission == nil || events[0].Admission.ReceiptID == "" ||
			!strings.HasPrefix(control, seam.HostGoalControlBegin+"\n") || !strings.HasSuffix(control, "\n"+seam.HostGoalControlEnd) ||
			!strings.Contains(control, `"schema":"gormlin.host_goal_control.v1"`) {
			t.Fatalf("unexpected host-control block: %s", control)
		}
		select {
		case id := <-terminal:
			if id != req.Command.OperationID {
				t.Fatalf("operation %s ended, want %s", id, req.Command.OperationID)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("continuation turn did not finish")
		}
		item, ok := store.ReadInboxItem(events[0].Admission.InboxItemID)
		if !ok || item.State != seam.InboxStateDelivered || item.OperationID != req.Command.OperationID {
			t.Fatalf("continuation inbox item was not delivered for operation %s: state=%s", req.Command.OperationID, item.State)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("continuation did not reach the test provider")
	}
}

func continuationTestProvider(t *testing.T, ctx context.Context, requests chan<- seam.DispatchRequest) (seam.RouteModelCoordinate, *providerruntime.Registry) {
	t.Helper()
	return routedTestProvider(t, ctx, &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		requests <- req
		err := sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
	}})
}

func routedTestProvider(t *testing.T, ctx context.Context, adapter seam.ProviderAdapter) (seam.RouteModelCoordinate, *providerruntime.Registry) {
	t.Helper()
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1,
		CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 1, BillingLaneID: "lane",
		VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, ExplicitUnverified: true,
	}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	providers := providerruntime.New(providerruntime.Options{})
	t.Cleanup(providers.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	candidate, err := providers.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key, AccountID: choice.AccountID, RouteType: choice.RouteTypeID,
		CredentialReference: choice.CredentialReference, CredentialGeneration: 1, Credential: fakeHandle{ref: choice.CredentialReference, gen: 1},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil }}},
		[]providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := providers.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	return choice, providers
}
