package bridge

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAPIKeyActivationPreservesProviderFailureCode(t *testing.T) {
	err := seam.TypedError{Code: seam.CodePolicyUnavailable, Message: "Provider configuration activation is held."}
	code, message := apiKeyError(err)
	if code != seam.CodePolicyUnavailable || message != err.Message {
		t.Fatalf("provider activation error was relabeled: code=%s message=%q", code, message)
	}
	code, message = apiKeyError(&err)
	if code != seam.CodePolicyUnavailable || message != err.Message {
		t.Fatalf("provider activation pointer error was relabeled: code=%s message=%q", code, message)
	}
}
