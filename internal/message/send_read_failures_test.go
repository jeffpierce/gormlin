package message

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sendReadFailureChoices struct {
	*fakeStore
	seam.ConversationModelChoiceStore
	seam.ConversationWindowChoiceStore
	fail func(context.Context, string, seam.OpaqueID) error
}

func (s *sendReadFailureChoices) ReadConversationEffortOverride(ctx context.Context, _ seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	if err := s.fail(ctx, "conversation_effort", id); err != nil {
		return "", err
	}
	return "high", nil
}

func (s *sendReadFailureChoices) ReadConversationWindowChoice(ctx context.Context, _ seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	if err := s.fail(ctx, "conversation_window", id); err != nil {
		return "", err
	}
	return seam.WindowChoiceFull, nil
}

type sendReadFailureTargetKey struct{}

func TestSendAdmissionReadFailureKeepsItsCause(t *testing.T) {
	for _, tc := range []struct {
		name, step, input string
	}{
		{"revision reader", "config_revision", "live configuration revision"},
		{"atomic snapshot reader", "admission_config", "live configuration snapshot"},
		{"general settings reader", "general_settings", "general settings snapshot"},
		{"route snapshot refresh", "admission_config", "live configuration snapshot for the current route"},
		{"chat effort reader", "conversation_effort", "saved reasoning effort"},
		{"chat window reader", "conversation_window", "saved context-window choice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			target, sibling := newTestCommand("affected-chat", "affected-head", 1), newTestCommand("sibling-chat", "sibling-head", 1)
			origin := seam.AcceptedOrigin{Kind: "local-gui"}
			target.Origin, sibling.Origin = &origin, &origin
			readStarted, releaseRead := make(chan struct{}), make(chan struct{})
			var reportStarted sync.Once
			failure := errors.New("injected reader failure")
			fail := func(ctx context.Context, step string, id seam.OpaqueID) error {
				if id != target.ConversationID || step != tc.step {
					return nil
				}
				reportStarted.Do(func() { close(readStarted) })
				select {
				case <-releaseRead:
					return failure
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			store := &sendReadFailureChoices{fakeStore: newFakeStore(), fail: fail}
			for _, cmd := range []seam.SendCommand{target, sibling} {
				store.seed(seam.Conversation{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: 1, StandingAgentID: cmd.StandingAgentID})
			}

			requests := make(chan seam.DispatchRequest, 2)
			adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
				requests <- req
				return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
			}}
			runtime := providerruntime.New(providerruntime.Options{Logger: slog.New(slog.DiscardHandler)})
			t.Cleanup(runtime.Close)
			if tc.name != "route snapshot refresh" {
				activateUsageBinding(t, runtime, 0, 1, 1, "payer", adapter)
			}
			var output syncBuffer
			done := make(chan seam.OpaqueID, 2)
			cfg := Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{},
				ConfigRevision: seam.ConfigRevisionInt(1), OnTerminal: func(id seam.OpaqueID) { done <- id },
				Logger: slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelWarn}))}
			settings := seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull, MaxTokens: 4096, Temperature: 1}
			readConfigFailure := func(ctx context.Context) error {
				id, _ := ctx.Value(sendReadFailureTargetKey{}).(seam.OpaqueID)
				return fail(ctx, tc.step, id)
			}
			switch tc.name {
			case "revision reader":
				cfg.ReadConfigRevision = func(ctx context.Context) (seam.ConfigRevision, error) {
					if err := readConfigFailure(ctx); err != nil {
						return seam.ConfigRevision{}, err
					}
					return seam.ConfigRevisionInt(1), nil
				}
			case "atomic snapshot reader":
				cfg.ReadAdmissionConfig = func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
					if err := readConfigFailure(ctx); err != nil {
						return seam.ConfigRevision{}, seam.GeneralSettings{}, err
					}
					return seam.ConfigRevisionInt(1), settings, nil
				}
			case "route snapshot refresh":
				adapter.bindingID = ""
				choice := activateSendReadFailureRoute(t, runtime, adapter)
				target.ModelBindingID, target.RouteModel = "", &choice.RouteModelIntent
				sibling.ModelBindingID, sibling.RouteModel = "", &choice.RouteModelIntent
				targetReads := 0
				cfg.ReadAdmissionConfig = func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
					if ctx.Value(sendReadFailureTargetKey{}) != target.ConversationID {
						return seam.ConfigRevisionInt(2), settings, nil
					}
					targetReads++
					if targetReads == 1 {
						return seam.ConfigRevisionInt(1), settings, nil
					}
					return seam.ConfigRevision{}, seam.GeneralSettings{}, readConfigFailure(ctx)
				}
				cfg.ReadRouteModelChoice = func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
					return choice, seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer"}, nil
				}
			case "general settings reader":
				cfg.ReadGeneralSettings = func(ctx context.Context) (seam.GeneralSettings, error) {
					if err := readConfigFailure(ctx); err != nil {
						return seam.GeneralSettings{}, err
					}
					return settings, nil
				}
			}
			a := New(cfg)
			t.Cleanup(a.Close)

			targetSink, siblingSink := &fakeSink{}, &fakeSink{}
			targetCtx := context.WithValue(ctx, sendReadFailureTargetKey{}, target.ConversationID)
			targetResult := sendDuringReadFailure(a, targetCtx, target, targetSink)
			select {
			case <-readStarted:
			case finished := <-targetResult:
				t.Fatalf("target send returned without reading %s: %+v", tc.step, finished)
			case <-ctx.Done():
				t.Fatalf("target send did not reach %s: %v", tc.step, ctx.Err())
			}

			// The target read stays blocked until the sibling gets through the same Authority.
			sent := waitSendDuringReadFailure(t, ctx, sendDuringReadFailure(a, ctx, sibling, siblingSink))
			if sent.err != nil || sent.accepted.State != seam.AcceptanceAccepted {
				t.Fatalf("sibling send = %+v, %v; want acceptance", sent.accepted, sent.err)
			}
			select {
			case id := <-done:
				if id != sent.accepted.OperationID {
					t.Fatalf("completed operation = %s; want sibling %s", id, sent.accepted.OperationID)
				}
			case <-ctx.Done():
				t.Fatalf("sibling did not complete while target read waited: %v", ctx.Err())
			}
			select {
			case req := <-requests:
				if req.Command.ConversationID != sibling.ConversationID || req.RequestSettings == nil ||
					req.RequestSettings.ConfiguredEffort != "high" || req.RequestSettings.ConfiguredEffortSource != "chat" ||
					req.RequestSettings.WindowChoice != seam.WindowChoiceFull || !req.RequestSettings.FullInputWindow {
					t.Fatalf("sibling provider request conversation=%s settings=%+v; want saved effort and full window", req.Command.ConversationID, req.RequestSettings)
				}
			default:
				t.Fatal("sibling completed without reaching the provider")
			}
			_, _, siblingResults, siblingErrors := siblingSink.snapshot()
			if len(siblingResults) != 1 || siblingResults[0].Outcome != seam.OutcomeCompleted || len(siblingErrors) != 0 {
				t.Fatalf("sibling reports results=%+v errors=%+v; want one completion", siblingResults, siblingErrors)
			}
			close(releaseRead)

			refused := waitSendDuringReadFailure(t, ctx, targetResult)
			accepted := refused.accepted
			if refused.err != nil || accepted.State != seam.AcceptanceRejected || accepted.OperationID == "" {
				t.Fatalf("target send = %+v, %v; want rejected acceptance", accepted, refused.err)
			}
			typed := accepted.Error
			if typed == nil || typed.Code != seam.CodePolicyUnavailable || typed.UnderlyingCause.Type != tc.step ||
				!strings.Contains(typed.Message, failure.Error()) || !strings.Contains(typed.UnderlyingCause.Message, failure.Error()) ||
				!strings.Contains(typed.Message, string(target.ConversationID)) || !strings.Contains(typed.Message, tc.input) {
				t.Fatalf("target typed error = %+v; want %s, target and reader cause", typed, tc.step)
			}
			_, stream, results, events := targetSink.snapshot()
			if len(stream) != 0 || len(results) != 0 || len(events) != 1 || events[0].OperationID != accepted.OperationID ||
				!reflect.DeepEqual(events[0].Error, *typed) || adapter.callCount() != 1 {
				t.Fatalf("target send emitted stream=%+v results=%+v errors=%+v or reached provider: calls=%d", stream, results, events, adapter.callCount())
			}
			checkSendReadFailureWarning(t, output.String(), accepted, tc.step, tc.input, failure)
		})
	}
}

type sendReadFailureResult struct {
	accepted seam.Accepted
	err      error
}

func sendDuringReadFailure(a *Authority, ctx context.Context, cmd seam.SendCommand, sink Sink) <-chan sendReadFailureResult {
	result := make(chan sendReadFailureResult, 1)
	go func() {
		accepted, err := a.Send(ctx, cmd, sink)
		result <- sendReadFailureResult{accepted: accepted, err: err}
	}()
	return result
}

func waitSendDuringReadFailure(t *testing.T, ctx context.Context, result <-chan sendReadFailureResult) sendReadFailureResult {
	t.Helper()
	select {
	case sent := <-result:
		return sent
	case <-ctx.Done():
		t.Fatalf("send did not return: %v", ctx.Err())
		return sendReadFailureResult{}
	}
}

func checkSendReadFailureWarning(t *testing.T, output string, accepted seam.Accepted, step, input string, failure error) {
	t.Helper()
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("invalid log record: %v: %s", err, line)
		}
		if record["level"] != "WARN" || record["msg"] != "unit.end" || record["unit_kind"] != "message.turn" ||
			record["operation_id"] != string(accepted.OperationID) {
			continue
		}
		count++
		fields, _ := record["fields"].(map[string]any)
		cause, _ := record["cause"].(map[string]any)
		inputCause, _ := fields["input_cause"].(string)
		detail, _ := cause["detail"].(string)
		if record["module"] != "message" || record["outcome"] != "refused" || record["effect_state"] != "none" ||
			fields["conversation_id"] != string(accepted.ConversationID) || fields["refusal_stage"] != step ||
			fields["unavailable_input"] != input || cause["type"] != step || cause["code"] != string(seam.CodePolicyUnavailable) ||
			fields["input_cause_type"] == "" || fields["input_cause_type"] == nil ||
			!strings.Contains(inputCause, failure.Error()) || !strings.Contains(detail, failure.Error()) {
			t.Fatalf("send refusal event lacked target, reason or effect: %s", line)
		}
	}
	if count != 1 {
		t.Fatalf("send refusal events = %d; want one: %s", count, output)
	}
}

func activateSendReadFailureRoute(t *testing.T, runtime *providerruntime.Registry, adapter seam.ProviderAdapter) seam.RouteModelCoordinate {
	t.Helper()
	choice := seam.RouteModelCoordinate{
		RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES",
			RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 2,
			BillingLaneID: "payer", VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary},
		ObservationProvenance: seam.RouteModelObservationUnavailable,
	}
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	candidate, err := runtime.PrepareRoutes(2, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: choice.AccountID, RouteType: choice.RouteTypeID,
		CredentialReference: choice.CredentialReference, CredentialGeneration: 1,
		Credential:      fakeHandle{ref: choice.CredentialReference, gen: 1},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil },
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(context.Background(), 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	return choice
}
