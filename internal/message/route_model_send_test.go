package message

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouteModelSendFreezesUnboundCoordinate(t *testing.T) {
	for _, provenance := range []seam.RouteModelObservationProvenance{seam.RouteModelObservationRetained, seam.RouteModelObservationUnavailable} {
		t.Run(string(provenance), func(t *testing.T) {
			ctx := context.Background()
			conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
			store := newFakeStore()
			store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
			choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
				AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES",
				RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 5,
				ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5",
				ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "observation",
			}, ObservationAt: time.Now().Add(-time.Minute).UTC(), ObservationProvenance: provenance}
			if provenance == seam.RouteModelObservationUnavailable {
				choice.ObservationAt = time.Time{}
			}
			adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				if req.Binding.ModelBindingID != "" || req.Binding.VendorModelID != choice.VendorModelID ||
					req.RouteModel == nil || *req.RouteModel != choice || req.Credential.Generation() != 5 {
					t.Errorf("adapter saw changed route/model: binding=%+v route=%+v", req.Binding, req.RouteModel)
				}
				if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted,
					MessageID: req.Command.MessageID, Terminal: true}); err != nil {
					return seam.DispatchOutcome{}, err
				}
				return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
			}}
			runtime := providerruntime.New(providerruntime.Options{})
			t.Cleanup(runtime.Close)
			key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
			candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key,
				AccountID: choice.AccountID, RouteType: choice.RouteTypeID,
				CredentialReference: choice.CredentialReference, CredentialGeneration: 5,
				Credential: fakeHandle{ref: choice.CredentialReference, gen: 5},
				AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
					if coordinate != choice.BindingProjection() {
						t.Fatal("adapter factory received changed model")
					}
					return adapter, nil
				}}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
				return providerruntime.Committed, nil
			}); err != nil {
				t.Fatal(err)
			}
			done := make(chan seam.OpaqueID, 1)
			authority := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{},
				ConfigRevision: seam.ConfigRevisionInt(1), OnTerminal: func(id seam.OpaqueID) { done <- id },
				ReadRouteModelChoice: func(_ context.Context, revision seam.ConfigRevision, expected seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
					if revision.String() != "1" || expected != choice.RouteModelIntent {
						t.Fatal("choice reader saw changed intent")
					}
					return choice, seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api"}, nil
				}})
			t.Cleanup(authority.Close)
			cmd := newTestCommand(conversationID, headID, 1)
			cmd.ModelBindingID = ""
			cmd.RouteModel = &choice.RouteModelIntent
			sink := &fakeSink{}
			accepted, err := authority.Send(ctx, cmd, sink)
			if err != nil || accepted.State != seam.AcceptanceAccepted || accepted.SelectedRouteModel == nil ||
				accepted.SelectedBinding.ModelBindingID != "" {
				t.Fatalf("route choice not accepted: %+v err=%v", accepted, err)
			}
			waitTerminal(t, done)
			_, _, results, _ := sink.snapshot()
			if len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted || results[0].ActualRouteModel == nil {
				t.Fatalf("route result not retained: %+v", results)
			}
			if len(store.completedReceipts) != 1 || store.completedReceipts[0].IntendedRouteModel == nil ||
				store.completedReceipts[0].ActualRouteModel == nil || store.completedReceipts[0].IntendedBinding.ModelBindingID != "" {
				t.Fatalf("route receipt not retained: %+v", store.completedReceipts)
			}
		})
	}
}

func TestSendUsesActiveRuntimeForNonNumericConfigRevision(t *testing.T) {
	ctx := context.Background()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
	}}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	activateUsageBinding(t, runtime, 0, 1, 1, "payer", adapter)
	done := make(chan seam.OpaqueID, 1)
	var logs bytes.Buffer
	a := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionString("late-effort-observation"),
		Logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), OnTerminal: func(id seam.OpaqueID) { done <- id }})
	t.Cleanup(a.Close)
	accepted, err := a.Send(ctx, newTestCommand(conversationID, headID, 1), &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("active runtime was blocked by observed revision: %+v err=%v", accepted, err)
	}
	waitTerminal(t, done)
	if adapter.callCount() != 1 {
		t.Fatalf("provider calls=%d, want 1", adapter.callCount())
	}
	if !strings.Contains(logs.String(), "runtime_revision_invalid") {
		t.Fatalf("invalid revision cause was not retained in diagnostics: %s", logs.String())
	}
}

func TestRouteRevisionMismatchEventuallyRefusesWithBothCoordinates(t *testing.T) {
	ctx := context.Background()
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	adapter := &fakeAdapter{}
	choice := activateSendReadFailureRoute(t, runtime, adapter)
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	var logs bytes.Buffer
	configReads, choiceReads := 0, 0
	a := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		Logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			configReads++
			return seam.ConfigRevisionInt(int64(configReads + 2)), seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull}, nil
		},
		ReadRouteModelChoice: func(_ context.Context, _ seam.ConfigRevision, expected seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			choiceReads++
			if expected != choice.RouteModelIntent {
				t.Errorf("route reader got changed selection: %+v", expected)
			}
			return choice, seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api"}, nil
		}})
	t.Cleanup(a.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &choice.RouteModelIntent

	selected := a.selectCurrentRouteModel(ctx, cmd, seam.ConfigRevisionInt(1), seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull})
	if selected.failure == nil || selected.failure.Code != seam.CodeConfigStale ||
		selected.failure.UnderlyingCause.Type != "runtime_revision_repeated_without_convergence" ||
		!strings.Contains(selected.failure.UnderlyingCause.Message, "envelope_revision=4 route_revision=2") {
		t.Fatalf("nonconvergent route revisions were not typed with both coordinates: %+v", selected.failure)
	}
	if choiceReads != 3 || configReads != 2 {
		t.Fatalf("route retry was not bounded: choices=%d config_reads=%d", choiceReads, configReads)
	}
	if !strings.Contains(logs.String(), "runtime_revision_repeated_without_convergence") ||
		!strings.Contains(logs.String(), "envelope_revision") || !strings.Contains(logs.String(), "route_revision") {
		t.Fatalf("nonconvergence receipt did not name the drift: %s", logs.String())
	}
}

func TestRouteModelSendResolvesCurrentCredentialWithoutChangingSelection(t *testing.T) {
	ctx := context.Background()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	current := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES",
		RouteGeneration: 4, CredentialReference: "new-credential", CredentialGeneration: 0,
		ConfigurationRevision: 3, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary,
	}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	selected := current.RouteModelIntent
	selected.RouteGeneration = 3
	selected.CredentialReference = "old-credential"
	selected.CredentialGeneration = 2
	selected.ConfigurationRevision = 99
	selected.ObservationID = "old-observation"
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if req.RouteModel == nil || req.RouteModel.CredentialGeneration != 6 ||
			req.RouteModel.VendorModelID != selected.VendorModelID || req.RouteModel.AccountID != selected.AccountID ||
			req.RouteModel.RouteInstanceID != selected.RouteInstanceID || req.RouteModel.BillingLaneID != selected.BillingLaneID ||
			req.Credential.ReferenceID() != current.CredentialReference || req.Credential.Generation() != 6 {
			t.Errorf("dispatch did not freeze current credential and selected route/model: %+v", req.RouteModel)
		}
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted,
			MessageID: req.Command.MessageID, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: current.RouteInstanceID, Generation: current.RouteGeneration}
	candidate, err := runtime.PrepareRoutes(2, nil, []providerruntime.RouteResource{{Key: key,
		AccountID: current.AccountID, RouteType: current.RouteTypeID,
		CredentialReference: current.CredentialReference, CredentialGeneration: 6,
		Credential: fakeHandle{ref: current.CredentialReference, gen: 6},
		AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
			if coordinate != current.BindingProjection() {
				t.Errorf("adapter received changed selection: %+v", coordinate)
			}
			return adapter, nil
		}}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan seam.OpaqueID, 1)
	var logs bytes.Buffer
	configReads, choiceReads := 0, 0
	authority := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{}, Logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		ConfigRevision: seam.ConfigRevisionInt(1), OnTerminal: func(id seam.OpaqueID) { done <- id },
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			configReads++
			if configReads == 1 {
				return seam.ConfigRevisionInt(1), seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull}, nil
			}
			// Two saves race this send: route choice observes revision 2, then
			// the atomic config reread sees the second save at revision 3.
			return seam.ConfigRevisionInt(3), seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull}, nil
		},
		ReadRouteModelChoice: func(_ context.Context, revision seam.ConfigRevision, expected seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			choiceReads++
			wantRevision := "1"
			choice := current
			if choiceReads == 1 {
				wantRevision = "1"
				choice.ConfigurationRevision = 2
			} else {
				wantRevision = "3"
			}
			if revision.String() != wantRevision || expected != selected {
				t.Errorf("reader lost selected intent or current revision: revision=%s expected=%+v", revision, expected)
			}
			return choice, seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api"}, nil
		}})
	t.Cleanup(authority.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID = ""
	cmd.RouteModel = &selected
	sink := &fakeSink{}
	accepted, err := authority.Send(ctx, cmd, sink)
	if err != nil || accepted.State != seam.AcceptanceAccepted || accepted.SelectedRouteModel == nil ||
		accepted.SelectedRouteModel.CredentialGeneration != 6 || accepted.SelectedRouteModel.ConfigurationRevision != 3 ||
		accepted.Envelope.ConfigRevision.String() != "3" || accepted.Envelope.ConfigRevision.String() !=
		strconv.FormatUint(accepted.SelectedRouteModel.ConfigurationRevision, 10) || configReads != 2 || choiceReads != 2 {
		t.Fatalf("route and accepted envelope did not converge after two saves: %+v err=%v reads=%d/%d", accepted, err, configReads, choiceReads)
	}
	waitTerminal(t, done)
	_, _, results, _ := sink.snapshot()
	if len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted {
		t.Fatalf("refreshed route did not complete: %+v", results)
	}
	if !strings.Contains(logs.String(), "runtime_config_revision_not_converged") {
		t.Fatalf("revision drift cause was not retained in diagnostics: %s", logs.String())
	}
}
