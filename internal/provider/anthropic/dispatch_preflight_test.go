package anthropic

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type preflightCodec func(seam.DispatchRequest) ([]byte, error)

func (f preflightCodec) EncodeBody(req seam.DispatchRequest) ([]byte, error) { return f(req) }

type expiredTestCredential struct{ discoveryCredential }

func (expiredTestCredential) Apply(*http.Request) error {
	return seam.TypedError{Code: seam.CodeAuthRejected, Phase: seam.PhaseCredential,
		Message:         "The Claude sign-in credential has expired. Sign in again with the Claude application.",
		UnderlyingCause: seam.UnderlyingCause{Source: "credentialsource.anthropic", Type: "credential_rejected"}}
}

func TestExpiredCredentialReturnsKnownNoEffect(t *testing.T) {
	adapter := NewAdapter("binding-a", nil, preflightCodec(func(seam.DispatchRequest) ([]byte, error) {
		return []byte(`{}`), nil
	}), nil, nil)
	credential := expiredTestCredential{discoveryCredential{ref: "credential-a", generation: 1}}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{
		Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, Credential: credential,
	}, &thinkingSink{})
	if err == nil || out.Started == nil || *out.Started || out.TerminalEventType != "" {
		t.Fatalf("expired credential must be a known no-effect preflight failure: started=%v terminal=%q err=%v", out.Started, out.TerminalEventType, err)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeAuthRejected {
		t.Fatalf("credential cause was lost: %v", err)
	}
}
