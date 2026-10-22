package credentialauthority

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestPrepareHoldCarriesTypedCause pins the producer half of the credential
// hold seam. providerhost classifies a startup hold on UnderlyingCause.Type
// alone; when every hold carried the bare constant "hold" there, the held
// shell's requalify gate closed and a rotated credential reached the repair
// surface with nothing to repair. The cause must survive the preparationFailure
// wrapper, and the hold identity must stay reachable in its sibling field.
func TestPrepareHoldCarriesTypedCause(t *testing.T) {
	for _, tc := range []struct {
		name      string
		holdID    string
		cause     string
		wantCause string
	}{
		{"rotated material", HoldHistoricalGeneration, HoldCauseMaterialChanged, "credential_material_changed"},
		{"unreadable fingerprint key", HoldHistoricalGeneration, HoldCauseFingerprintKey, "fingerprint_key_unavailable"},
		{"bounded fallback", HoldChildMutationFence, HoldCauseCredentialHold, "credential_hold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := prepareHold(tc.holdID, tc.cause, "observed identity no longer matches")

			var typed seam.TypedError
			if !errors.As(err, &typed) {
				t.Fatalf("hold does not carry a seam.TypedError: %v", err)
			}
			if typed.UnderlyingCause.Type != tc.wantCause {
				t.Errorf("UnderlyingCause.Type = %q, want %q", typed.UnderlyingCause.Type, tc.wantCause)
			}
			if typed.Code == "" {
				t.Error("hold carries no seam code for the host to surface")
			}

			var authority *AuthorityError
			if !errors.As(err, &authority) || authority.HoldInfo == nil {
				t.Fatalf("hold identity is unreachable: %v", err)
			}
			if authority.HoldInfo.ID != tc.holdID {
				t.Errorf("HoldInfo.ID = %q, want %q", authority.HoldInfo.ID, tc.holdID)
			}
			// The description is the operator-facing message; the remediation is
			// the action. These two used to be passed transposed.
			if authority.HoldInfo.Message != "observed identity no longer matches" {
				t.Errorf("HoldInfo.Message = %q, want the hold description", authority.HoldInfo.Message)
			}
			if authority.HoldInfo.Action == authority.HoldInfo.Message {
				t.Error("HoldInfo.Action repeats the description instead of naming a remediation")
			}
		})
	}
}

// TestHoldErrorDefaultsToBoundedCause keeps the mutation/ownership/capacity hold
// sites, which still use the three-argument holdError, on a typed cause rather
// than back on the untyped constant.
func TestHoldErrorDefaultsToBoundedCause(t *testing.T) {
	var typed seam.TypedError
	if !errors.As(capacityFailure("sources"), &typed) {
		t.Fatal("capacity hold does not carry a seam.TypedError")
	}
	if typed.UnderlyingCause.Type != HoldCauseCredentialHold {
		t.Errorf("UnderlyingCause.Type = %q, want %q", typed.UnderlyingCause.Type, HoldCauseCredentialHold)
	}
}
