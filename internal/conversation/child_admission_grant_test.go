package conversation

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A DAG run passes its frozen operator grant on the child command. The
// command's JSON canonicalization must not drop it: OperatorGrant is tagged
// json:"-", and before this fix the round trip returned it as nil, so every
// DAG worker conversation was created without a grant and its first dispatch
// was refused with operator_grant_missing (2026-12-08, run 0930743d…).
func TestPrepareChildAdmissionKeepsOperatorGrant(t *testing.T) {
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: seam.StandingAgentID, HeadID: seam.NewOpaqueID()}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	grant := &seam.OperatorGrantSnapshot{PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID,
		PermissionTier:    seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: "admin_default", ConfigRevision: seam.ConfigRevisionInt(5)},
		PermissionCeiling: seam.PermissionTierFull, WorkspaceRoot: "/"}
	cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent,
		ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture"), OperatorGrant: grant}
	prepared, err := prepareChildAdmission(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(prepared.cmd.OperatorGrant, grant) {
		t.Fatalf("operator grant after canonicalization = %#v, want %#v", prepared.cmd.OperatorGrant, grant)
	}
	if prepared.cmd.OperatorGrant == grant {
		t.Fatal("canonicalization must copy the grant, not alias the caller's")
	}
	// The grant stays out of the accepted command bytes (json:"-"); it is
	// persisted separately in the child root and the ChildAdmission.
	if len(prepared.acceptedJSON) == 0 || bytes.Contains(prepared.acceptedJSON, []byte("operator_grant")) {
		t.Fatalf("accepted command bytes must not carry the grant: %s", prepared.acceptedJSON)
	}
}
