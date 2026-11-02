package bridge

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLegacyBindingRetirementReachesBothBridgeReplies(t *testing.T) {
	const message = "Model-binding commands are retired. Connect the account and route without a model, then choose a model in Chat."
	err := seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: message, CauseType: seam.RefusalPolicyHold,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-route-model-choice.v2", Type: "binding_creation_retired", Message: message}}
	for name, classify := range map[string]func(error) (seam.Code, string){
		"add":        modelAddError,
		"enrollment": providerEnrollmentError,
	} {
		code, visible := classify(err)
		if code != seam.CodeProtocolUnqualified || visible != message {
			t.Errorf("%s lost actionable retirement reason: code=%s message=%q", name, code, visible)
		}
	}
	if got := typedRefusal(err); got != seam.RefusalPolicyHold {
		t.Errorf("retirement refusal lost on bridge error: %s", got)
	}
}
