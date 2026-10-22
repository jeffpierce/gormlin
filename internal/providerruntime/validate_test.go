package providerruntime

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type delegatedValidationCredential struct{}

func (delegatedValidationCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (delegatedValidationCredential) Generation() int64                       { return 1 }
func (delegatedValidationCredential) AuthClass() seam.AuthClass {
	return seam.AuthClassDelegatedAccount
}

type delegatedValidationAdapter struct{}

func (delegatedValidationAdapter) BindingID() seam.OpaqueID { return "binding" }
func (delegatedValidationAdapter) Dispatch(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
	return seam.DispatchOutcome{}, nil
}

func TestValidateBindingAcceptsDelegatedAccountRelay(t *testing.T) {
	err := validateBinding(PreparedBinding{
		Binding: seam.BindingCoordinate{
			ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
			RouteTypeID: "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY", RouteGeneration: 1,
			VendorModelID: "remote-model", ExecutionMode: seam.ExecutionModeOrdinary,
		},
		Metadata:            seam.UsageBindingMetadata{VendorID: "VENDOR-OLLAMA", BillingLaneID: "subscription", IntendedClass: "subscription"},
		CredentialReference: "credential", CredentialGeneration: 1,
		ExpectedAuthClass: seam.AuthClassDelegatedAccount,
		Credential:        delegatedValidationCredential{}, Adapter: delegatedValidationAdapter{},
	})
	if err != nil {
		t.Fatalf("delegated relay binding rejected: %v", err)
	}
}
