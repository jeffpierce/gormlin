package appserver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInterruptRPCCauseUsesBoundedServerStates(t *testing.T) {
	tests := []struct {
		name, message, want string
	}{
		{name: "inactive", message: "no active turn to interrupt", want: "turn_not_active"},
		{name: "mismatch", message: "expected active turn id turn-a but found turn-b", want: "turn_id_mismatch"},
		{name: "other", message: "request rejected", want: "interrupt_invalid_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cause, keepReady := interruptRPCCause(MethodTurnInterrupt, rpcError{Code: -32600, Message: tc.message})
			if !keepReady || cause != tc.want {
				t.Fatalf("cause=%q keepReady=%v, want %q,true", cause, keepReady, tc.want)
			}
		})
	}
	if cause, keepReady := interruptRPCCause(MethodTurnStart, rpcError{Code: -32600, Message: "no active turn to interrupt"}); keepReady || cause != "" {
		t.Fatalf("non-interrupt classification=%q,%v", cause, keepReady)
	}
}

func TestInterruptTypedErrorIsProtocolRejection(t *testing.T) {
	err := &CapturedAuthError{Cause: "turn_not_active", Code: -32600}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatal("captured error did not expose typed error")
	}
	if typed.Code != seam.CodeProviderRejected || typed.Retryability != seam.RetryReconcileFirst || typed.Resumption != seam.ResumptionReconcileBeforeRetry {
		t.Fatalf("typed lifecycle error=%#v", typed)
	}
	if typed.UnderlyingCause.Source != "provider.codex.protocol" || typed.UnderlyingCause.Type != "turn_not_active" || typed.UnderlyingCause.ProviderStatus != "rpc:-32600" {
		t.Fatalf("typed lifecycle cause=%#v", typed.UnderlyingCause)
	}
	if strings.Contains(strings.ToLower(typed.Message), "auth") {
		t.Fatalf("lifecycle error retained auth message: %q", typed.Message)
	}
}

func TestAuthRPCFailureRetainsAuthRejection(t *testing.T) {
	typed := (&CapturedAuthError{Cause: "rpc_failure", Code: -32603}).typed()
	if typed.Code != seam.CodeAuthRejected || typed.UnderlyingCause.Source != "provider.codex.auth" || typed.UnderlyingCause.Type != "rpc_failure" {
		t.Fatalf("auth failure classification=%#v", typed)
	}
}

func TestCompactionRPCRefusalIsNotReportedAsAuthenticationFailure(t *testing.T) {
	typed := (&CapturedAuthError{Cause: "context_compaction_request_rejected", Code: -32600}).typed()
	if typed.Code != seam.CodeProviderRejected || typed.UnderlyingCause.Source != "provider.codex.compaction" ||
		typed.UnderlyingCause.Type != "context_compaction_request_rejected" || typed.UnderlyingCause.ProviderStatus != "rpc:-32600" {
		t.Fatalf("compaction refusal classification=%#v", typed)
	}
	if strings.Contains(strings.ToLower(typed.Message), "auth") {
		t.Fatalf("compaction refusal exposed auth-gate message: %q", typed.Message)
	}
}

func TestCapturedAuthMethodAdmissionKeepsSettingsNarrow(t *testing.T) {
	if !allowedCapturedMethod(MethodThreadSettingsUpdate) {
		t.Fatal("thread/settings/update must be admitted for authenticated standing-agent updates")
	}
	for _, method := range []string{"account/read", "account/login/start", "initialize", "thread/fork"} {
		if allowedCapturedMethod(method) {
			t.Fatalf("unowned method admitted: %q", method)
		}
	}
	conn := &Conn{done: make(chan struct{})}
	gate := &CapturedAuthSession{conn: conn}
	gate.state.Store(authStateReady)
	err := gate.Do(context.Background(), "account/read", nil, nil)
	var captured *CapturedAuthError
	if !errors.As(err, &captured) || captured == nil || captured.Cause != "method_refused" {
		t.Fatalf("captured gate refusal=%v", err)
	}
	if gate.State() != AuthStateReady {
		t.Fatalf("local refusal changed auth state to %q", gate.State())
	}
	typed := (&CapturedAuthError{Cause: "method_refused"}).typed()
	if typed.Code != seam.CodeProtocolUnqualified || typed.Phase != seam.PhaseValidation ||
		typed.Retryability != seam.RetryNever || typed.Presentation != seam.PresentationPolicyHold {
		t.Fatalf("local method refusal classification=%#v", typed)
	}
	if typed.UnderlyingCause.Source != "provider.codex.auth" ||
		typed.UnderlyingCause.Type != "method_refused" ||
		typed.UnderlyingCause.Message != "local method admission refusal" {
		t.Fatalf("local method refusal cause=%#v", typed.UnderlyingCause)
	}
}
