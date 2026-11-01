package codex

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAcceptedProviderDefaultIsOmittedFromTurnStart(t *testing.T) {
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: seam.ProviderDefaultEffort,
		MaxTokens: 2048, Temperature: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &localRefusalTransport{}
	control := &seam.ContinuationControl{
		Decision:    seam.ContinuationDecision{Mode: seam.ContinuationEmpty},
		BeforeTurn:  func(context.Context, seam.ContinuationDecision, seam.ProviderSession) error { return nil },
		ObserveTurn: func(context.Context, seam.ProviderSession) error { return errors.New("stop after captured turn/start") },
		Authorize: func(context.Context, seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			return seam.ContinuationDecision{}, &seam.TypedError{Code: seam.CodeUnsafeRetry}
		},
	}
	req := seam.DispatchRequest{PermissionTier: testFullTier, Command: seam.SendCommand{Input: seam.TextContent("hello")},
		Continuation: control, Credential: localRefusalCredential{},
		Binding:         seam.BindingCoordinate{VendorModelID: "gpt-6"},
		RequestSettings: settings, ReasoningEffort: settings.Effort}
	a := New("binding", transport, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := a.Dispatch(context.Background(), req, nil); err == nil {
		t.Fatal("expected the observation stop after the fake turn/start call")
	}
	for i, method := range transport.methods {
		if method != methodTurnStart {
			continue
		}
		params, ok := transport.params[i].(turnStartParams)
		if !ok {
			t.Fatalf("captured turn/start parameter type = %T", transport.params[i])
		}
		if params.Effort != "" {
			t.Fatalf("provider_default leaked into actual Adapter.Dispatch turn/start: %#v", params)
		}
		return
	}
	t.Fatalf("adapter never issued turn/start: %v", transport.methods)
}
