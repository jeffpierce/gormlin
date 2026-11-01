package message

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAcceptedModelFactsAndSettingsAreDetached(t *testing.T) {
	ctx := context.Background()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	supported := true
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 5, ConfigurationRevision: 1,
		BillingLaneID: "payer", VendorModelID: "future-unreleased-model", ExecutionMode: seam.ExecutionModeOrdinary,
		ObservationID: "observation"}, ObservationAt: time.Now().UTC(), ObservationProvenance: seam.RouteModelObservationRetained,
		Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{"future-effort": {Supported: &supported}}}, Thinking: &seam.ModelThinkingCapability{Types: map[string]seam.ModelCapabilitySupport{"adaptive": {Supported: &supported}}}}}
	settings := seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull, ThinkingLevel: "future-effort", MaxTokens: 4096, Temperature: 0.7}
	entered, resume := make(chan struct{}), make(chan struct{})
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		close(entered)
		<-resume
		if req.RequestSettings == nil || req.RequestSettings.Effort != "future-effort" || req.ReasoningEffort != "future-effort" ||
			req.MaxTokens != 4096 || req.Temperature == nil || *req.Temperature != 0.7 ||
			req.RouteModel == nil || !*req.RouteModel.Capabilities.Thinking.Types["adaptive"].Supported {
			t.Errorf("accepted request mutated: settings=%+v route=%+v", req.RequestSettings, req.RouteModel)
		}
		// A consumer cannot mutate the accepted settings/facts via its snapshot.
		req.RequestSettings.Effort = "adapter-mutated"
		*req.RouteModel.Capabilities.Thinking.Types["adaptive"].Supported = false
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, sink.Emit(seam.StreamEvent{Sequence: 0,
			EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	}}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: 4}
	candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key, AccountID: "account", RouteType: "route-type",
		CredentialReference: "credential", CredentialGeneration: 5, Credential: fakeHandle{ref: "credential", gen: 5},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil }}},
		[]providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan seam.OpaqueID, 1)
	authority := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{}, OnTerminal: func(id seam.OpaqueID) { done <- id },
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			return seam.ConfigRevisionInt(1), settings, nil
		},
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return choice, seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer"}, nil
		}})
	t.Cleanup(authority.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &choice.RouteModelIntent
	accepted, err := authority.Send(ctx, cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("not accepted: %+v %v", accepted, err)
	}
	<-entered
	accepted.RequestSettings.Effort = "caller-mutated"
	*accepted.SelectedRouteModel.Capabilities.Thinking.Types["adaptive"].Supported = false
	supported = false
	settings.ThinkingLevel, settings.Temperature = seam.ProviderDefaultEffort, 0.3
	close(resume)
	waitTerminal(t, done)
	receipt := store.completedReceipts[0]
	if receipt.RequestSettings.Effort != "future-effort" || !*receipt.IntendedRouteModel.Capabilities.Thinking.Types["adaptive"].Supported {
		t.Fatalf("receipt lost captured plan: %+v", receipt)
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	var recovered seam.Receipt
	if err := json.Unmarshal(encoded, &recovered); err != nil {
		t.Fatal(err)
	}
	if recovered.RequestSettings.Effort != "future-effort" || !seam.EqualRouteModelCoordinates(receipt.IntendedRouteModel, recovered.IntendedRouteModel) {
		t.Fatal("durable JSON changed accepted facts/settings")
	}
}

func TestEveryInvocationRestoresAcceptedPlanAndProviderDefault(t *testing.T) {
	for _, effort := range []string{"future-effort", seam.ProviderDefaultEffort} {
		settings := seam.CaptureModelRequestSettings(seam.GeneralSettings{ThinkingLevel: effort, MaxTokens: 2048, Temperature: 1})
		job := &dispatchJob{op: &opState{requestSettings: settings}, routeModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{
			Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}}}}}
		req := seam.DispatchRequest{}
		applyAcceptedModelSettings(&req, job)
		req.RequestSettings.Effort, req.ReasoningEffort = "mutated", "mutated"
		req.RouteModel.Capabilities.Effort.Default = "mutated"
		applyAcceptedModelSettings(&req, job)
		if req.RequestSettings.Effort != settings.Effort || req.ReasoningEffort != settings.Effort || req.RouteModel.Capabilities.Effort.Default != "" {
			t.Fatalf("redispatch plan changed for %s", effort)
		}
		if effort == seam.ProviderDefaultEffort && req.ReasoningEffort != "" {
			t.Fatal("sentinel leaked to native setting")
		}
	}
}

func TestAcceptedProviderDefaultEffortNeverReachesNativeRequest(t *testing.T) {
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: seam.ProviderDefaultEffort,
		MaxTokens: 2048, Temperature: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if settings.RequestedEffort != seam.ProviderDefaultEffort || settings.EffortSource != "admin" ||
		settings.EffortMode != seam.ModelEffortProviderDefault || settings.Effort != "" {
		t.Fatalf("accepted provider default lost its requested/source facts or leaked as native effort: %+v", settings)
	}
	job := &dispatchJob{op: &opState{requestSettings: settings}}
	var req seam.DispatchRequest
	applyAcceptedModelSettings(&req, job)
	if req.RequestSettings.RequestedEffort != seam.ProviderDefaultEffort || req.RequestSettings.EffortSource != "admin" ||
		req.RequestSettings.Effort != "" || req.ReasoningEffort != "" {
		t.Fatalf("accepted provider default leaked through the native invocation: %+v", req)
	}
}

func TestStandingAgentRequestOverridesAreCapturedAndDetached(t *testing.T) {
	base := seam.GeneralSettings{ThinkingLevel: "medium", MaxTokens: 2048, Temperature: 1}
	maxTokens, window, temperature, thinking := 8192, 64000, 0.4, "adaptive"
	settings, err := seam.CaptureAcceptedModelRequestSettings(base, &seam.StandingAgentDefinition{
		MaxTokens: &maxTokens, ContextWindow: &window, Temperature: &temperature, Thinking: &thinking,
	})
	if err != nil {
		t.Fatal(err)
	}
	if settings.Effort != "medium" || settings.MaxTokens != 8192 || settings.Temperature == nil || *settings.Temperature != .4 ||
		settings.ContextWindowTokens == nil || *settings.ContextWindowTokens != 64000 || settings.Thinking != "adaptive" {
		t.Fatalf("standing-agent request overrides were not captured: %+v", settings)
	}
	copy := seam.CloneModelRequestSettings(settings)
	*copy.ContextWindowTokens = 128
	*copy.Temperature = 1.7
	if *settings.ContextWindowTokens != 64000 || *settings.Temperature != .4 {
		t.Fatal("accepted numeric settings share mutable pointers")
	}
}

func TestInvalidStandingAgentNumericRequestPreferencesAreRejected(t *testing.T) {
	for name, definition := range map[string]*seam.StandingAgentDefinition{
		"maxTokens":     {MaxTokens: intPointer(0)},
		"contextWindow": {ContextWindow: intPointer(-1)},
		"temperature":   {Temperature: floatPointer(2.1)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{MaxTokens: 1024, Temperature: 1}, definition); err == nil {
				t.Fatal("invalid configured preference was accepted")
			}
		})
	}
}

func TestEffortHierarchyFreezesChatAgentAndAdminSources(t *testing.T) {
	agentEffort, legacyLevel := "high", "medium"
	agent := &seam.StandingAgentDefinition{Effort: &agentEffort, ThinkingLevel: &legacyLevel}
	for _, test := range []struct{ chat, want, source string }{
		{"", "high", "agent"}, {"provider_default", "", "chat"},
	} {
		settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: "low", MaxTokens: 1024, Temperature: 1}, agent, test.chat)
		wantRequested := test.chat
		if wantRequested == "" {
			wantRequested = test.want
		}
		if err != nil || settings.Effort != test.want || settings.RequestedEffort != wantRequested || settings.EffortSource != test.source {
			t.Fatalf("resolved effort=%q requested=%q source=%q, want %q/%q from %q (err %v)", settings.Effort, settings.RequestedEffort, settings.EffortSource, test.want, wantRequested, test.source, err)
		}
	}
	deleteEffort := &seam.StandingAgentDefinition{ThinkingLevel: &legacyLevel}
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: "low", MaxTokens: 1024, Temperature: 1}, deleteEffort)
	if err != nil || settings.Effort != "medium" || settings.EffortSource != "agent" {
		t.Fatalf("legacy agent thinkingLevel fallback lost: %+v %v", settings, err)
	}
	adminOnly, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: "low", MaxTokens: 1024, Temperature: 1}, nil)
	if err != nil || adminOnly.Effort != "low" || adminOnly.EffortSource != "admin" {
		t.Fatalf("Admin effort fallback lost: %+v %v", adminOnly, err)
	}
}

func TestPositiveAgentMaxTokensHasNoInventedLocalCeiling(t *testing.T) {
	large := 2_000_000
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{MaxTokens: 1024, Temperature: 1},
		&seam.StandingAgentDefinition{MaxTokens: &large})
	if err != nil || settings.MaxTokens != int64(large) {
		t.Fatalf("positive scalar was rejected by an invented ceiling: %+v %v", settings, err)
	}
}

func TestThinkingPreferenceDispositionIsCapturedWithoutChangingEffort(t *testing.T) {
	thinking := "adaptive"
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: "high", MaxTokens: 1024, Temperature: 1},
		&seam.StandingAgentDefinition{Thinking: &thinking})
	if err != nil {
		t.Fatal(err)
	}
	for _, routeType := range []string{"RT-ANTHROPIC-SUBSCRIPTION-MESSAGES", "RT-ANTHROPIC-API-MESSAGES"} {
		current := seam.CloneModelRequestSettings(settings)
		qualifyThinkingPreference(current, seam.BindingCoordinate{RouteTypeID: seam.OpaqueID(routeType)}, nil)
		if current.ThinkingDisposition != "applied" || current.ThinkingReason != "anthropic_adaptive_wire" || current.Effort != "high" {
			t.Fatalf("explicit adaptive preference was not accurately retained for %s: %+v", routeType, current)
		}
	}
	capabilityFalse := false
	for name, capability := range map[string]*seam.ModelThinkingCapability{
		"thinking": {Supported: &capabilityFalse, Types: map[string]seam.ModelCapabilitySupport{"adaptive": {Supported: func() *bool { v := true; return &v }()}}},
		"adaptive": {Supported: func() *bool { v := true; return &v }(), Types: map[string]seam.ModelCapabilitySupport{"adaptive": {Supported: &capabilityFalse}}},
	} {
		current := seam.CloneModelRequestSettings(settings)
		route := &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{Thinking: capability}}
		qualifyThinkingPreference(current, seam.BindingCoordinate{RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, route)
		if current.ThinkingDisposition != "not_applied" || current.Effort != "high" {
			t.Fatalf("negative %s capability did not match codec behavior: %+v", name, current)
		}
	}
	unsupported := seam.CloneModelRequestSettings(settings)
	qualifyThinkingPreference(unsupported, seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER"}, nil)
	if unsupported.ThinkingDisposition != "not_applied" || unsupported.ThinkingReason != "unsupported_provider_route" || unsupported.Effort != "high" {
		t.Fatalf("unsupported route disposition or effort changed: %+v", unsupported)
	}
}

func intPointer(value int) *int           { return &value }
func floatPointer(value float64) *float64 { return &value }
