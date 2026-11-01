package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localRefusalTransport struct {
	methods        []string
	params         []any
	refuseSettings bool
}

func (*localRefusalTransport) Dial(context.Context, []string) error { return nil }
func (t *localRefusalTransport) Do(_ context.Context, method string, params any) (json.RawMessage, error) {
	t.methods = append(t.methods, method)
	t.params = append(t.params, params)
	if method == methodThreadSettingsUpdate && t.refuseSettings {
		return nil, &seam.TypedError{
			Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationPolicyHold,
			Message:         "codex method is outside the authenticated transport allowlist",
			UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.auth", Type: "method_refused", Message: "local method admission refusal"},
		}
	}
	if method == methodTurnStart {
		return json.RawMessage(`{"turnId":"turn-1"}`), nil
	}
	return json.RawMessage(`{"thread":{"id":"thread-1","historyMode":"legacy","status":{"type":"idle"},"turns":[]}}`), nil
}
func (*localRefusalTransport) Notifications() <-chan InboundMessage { return nil }
func (*localRefusalTransport) Close() error                         { return nil }

type localRefusalCredential struct{}

func (localRefusalCredential) ReferenceID() seam.CredentialReferenceID { return "credential-1" }
func (localRefusalCredential) Generation() int64                       { return 1 }
func (localRefusalCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (localRefusalCredential) Env() []string                           { return nil }

func TestDispatchPreservesLocalSettingsRefusal(t *testing.T) {
	if typed, ok := localMethodRefusal(&seam.TypedError{UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.auth", Type: "method_refused"}}); !ok || typed.UnderlyingCause.Type != "method_refused" {
		t.Fatalf("helper did not preserve local refusal: %#v %v", typed, ok)
	}
	transport := &localRefusalTransport{refuseSettings: true}
	authorizeCalls := 0
	control := &seam.ContinuationControl{
		Decision: seam.ContinuationDecision{Mode: seam.ContinuationResume, Session: &seam.ProviderSession{ProviderSessionID: "thread-1"}},
		Authorize: func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			if remote.Complete && remote.Failure == "" {
				return seam.ContinuationDecision{Mode: seam.ContinuationResume, Session: &seam.ProviderSession{ProviderSessionID: remote.ThreadID, ProviderTurnID: remote.TurnID}}, nil
			}
			authorizeCalls++
			return seam.ContinuationDecision{}, &seam.TypedError{Code: seam.CodeUnsafeRetry}
		},
		BeforeTurn: func(context.Context, seam.ContinuationDecision, seam.ProviderSession) error {
			t.Fatal("turn started after local settings refusal")
			return nil
		},
		ObserveTurn: func(context.Context, seam.ProviderSession) error {
			t.Fatal("turn observation started after local settings refusal")
			return nil
		},
	}
	req := seam.DispatchRequest{PermissionTier: testFullTier,
		Command:      seam.SendCommand{Input: seam.TextContent("hello")},
		Continuation: control,
		Credential:   localRefusalCredential{},
		Binding:      seam.BindingCoordinate{VendorModelID: "model-1"},
	}
	a := New("binding-1", transport, slog.New(slog.NewTextHandler(io.Discard, nil)))
	out, err := a.Dispatch(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("local refusal returned raw error: %v", err)
	}
	if out.Failure == nil || out.Failure.UnderlyingCause.Source != "provider.codex.auth" || out.Failure.UnderlyingCause.Type != "method_refused" {
		t.Fatalf("failure=%#v", out.Failure)
	}
	if out.Started == nil || *out.Started {
		t.Fatalf("started=%v", out.Started)
	}
	if authorizeCalls != 0 {
		t.Fatalf("resume uncertainty authorization calls=%d", authorizeCalls)
	}
	if len(transport.methods) != 4 || transport.methods[0] != "thread/read" || transport.methods[1] != "thread/read" || transport.methods[2] != methodThreadResume || transport.methods[3] != methodThreadSettingsUpdate {
		t.Fatalf("provider methods=%v", transport.methods)
	}
}

func TestResumeLoadsBeforeSettingsAndPreservesClearPayload(t *testing.T) {
	transport := &localRefusalTransport{}
	control := &seam.ContinuationControl{
		Decision: seam.ContinuationDecision{Mode: seam.ContinuationResume, Session: &seam.ProviderSession{ProviderSessionID: "thread-1"}},
		Authorize: func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			if remote.Complete && remote.Failure == "" {
				return seam.ContinuationDecision{Mode: seam.ContinuationResume, Session: &seam.ProviderSession{ProviderSessionID: remote.ThreadID, ProviderTurnID: remote.TurnID}}, nil
			}
			return seam.ContinuationDecision{}, &seam.TypedError{Code: seam.CodeUnsafeRetry}
		},
		BeforeTurn:  func(context.Context, seam.ContinuationDecision, seam.ProviderSession) error { return nil },
		ObserveTurn: func(context.Context, seam.ProviderSession) error { return errors.New("stop after turn identity") },
	}
	req := seam.DispatchRequest{PermissionTier: testFullTier,
		Command:      seam.SendCommand{Input: seam.TextContent("hello")},
		Continuation: control,
		Credential:   localRefusalCredential{},
		Binding:      seam.BindingCoordinate{VendorModelID: "model-1"},
	}
	a := New("binding-1", transport, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, _ = a.Dispatch(context.Background(), req, nil)

	// This fake thread is legacy: one read without turns names its history
	// mode, the second reads its turns, then resume, settings and the turn.
	if len(transport.methods) < 5 ||
		transport.methods[0] != "thread/read" ||
		transport.methods[1] != "thread/read" ||
		transport.methods[2] != methodThreadResume ||
		transport.methods[3] != methodThreadSettingsUpdate ||
		transport.methods[4] != methodTurnStart {
		t.Fatalf("resume/settings/turn order=%v", transport.methods)
	}
	settings, ok := transport.params[3].(map[string]any)
	if !ok {
		t.Fatalf("settings params type=%T", transport.params[3])
	}
	collaboration, ok := settings["collaborationMode"].(map[string]any)
	if !ok {
		t.Fatalf("collaboration settings type=%T", settings["collaborationMode"])
	}
	values, ok := collaboration["settings"].(map[string]any)
	clear, clearOK := values["developer_instructions"].(string)
	if !ok || !clearOK || !strings.Contains(clear, "Earlier instructions supplied by a Gormlin standing-agent definition") || !strings.Contains(clear, "No standing-agent instructions apply.") {
		t.Fatalf("clear revocation payload=%#v", values)
	}
}

func TestStandingAgentInstructionWrapperPreservesCurrentDefinition(t *testing.T) {
	const definition = "Keep this exact definition text.\nSecond line."
	wrapped := composeStandingAgentInstructions(definition)
	if !strings.Contains(wrapped, definition) || !strings.Contains(wrapped, "Earlier instructions supplied by a Gormlin standing-agent definition") {
		t.Fatalf("wrapped definition=%q", wrapped)
	}
	empty := composeStandingAgentInstructions("")
	if !strings.Contains(empty, "No standing-agent instructions apply.") || !strings.Contains(empty, "superseded") {
		t.Fatalf("empty revocation=%q", empty)
	}
}
