package jobcontrol

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestForegroundParentCompatibilityPreservesQualifiedIdentity(t *testing.T) {
	original := seam.JobParent{OperationID: "operation", UsageAttemptID: "attempt", Binding: seam.WorkBindingIntent{
		ModelBindingID: "binding", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}}
	current := original
	current.Binding.CredentialSourceID = ""
	if !compatibleJobParent(current, original) || !compatibleJobParent(original, current) || original.Binding.CredentialSourceID != "source" {
		t.Fatal("missing source row changed a qualified parent")
	}
	current = original
	current.Binding.CredentialSourceID = "other-source"
	if compatibleJobParent(current, original) {
		t.Fatal("different known source rows matched")
	}
	current = original
	current.Binding.CredentialSourceID, current.Binding.CredentialReferenceID = "", "other-credential"
	if compatibleJobParent(current, original) {
		t.Fatal("different credential references matched")
	}
	current = original
	current.Binding.CredentialSourceID, current.Binding.BillingLaneID = "", "other-payer"
	if compatibleJobParent(current, original) {
		t.Fatal("different payers matched")
	}
	current = original
	current.UsageAttemptID = "other-attempt"
	if compatibleJobParent(current, original) {
		t.Fatal("different attempts matched")
	}
}
