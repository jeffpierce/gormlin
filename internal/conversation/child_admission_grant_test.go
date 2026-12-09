package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGChildGrantSurvivesCanonicalization(t *testing.T) {
	grant := &seam.OperatorGrantSnapshot{
		PrincipalID: "operator", ConversationID: "parent", StandingAgentID: "parent-agent",
		PermissionTier:    seam.ResolvedPermissionTier{Tier: seam.PermissionTierPlan, ConfigRevision: seam.ConfigRevisionInt(1)},
		PermissionCeiling: seam.PermissionTierPlan,
		WorkerConstraints: []seam.OperatorWorkerConstraint{{ConversationID: "worker", StandingAgentID: "worker-agent", Ceiling: seam.PermissionTierPlan}},
	}
	wantGrant := grant.Clone()
	parent := seam.ConversationCoordinate{ConversationID: "parent", HeadID: "parent-head", StandingAgentID: "parent-agent"}
	command := seam.ChildCreateCommand{
		CommandID: "child-command", ProducerRevision: 1, ExpectedConfigRevision: 1,
		Source: parent, Destination: parent, ChildStandingAgentID: "child-agent",
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
			VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"},
		OperatorGrant: grant,
	}
	prepared, err := (&Store{}).PrepareChildAdmission(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.inner.cmd.OperatorGrant == grant || !reflect.DeepEqual(prepared.inner.cmd.OperatorGrant, wantGrant) {
		t.Fatalf("prepared command did not retain a cloned grant: %+v", prepared.inner.cmd.OperatorGrant)
	}
	grant.WorkerConstraints[0].Ceiling = seam.PermissionTierFull
	if !reflect.DeepEqual(prepared.inner.cmd.OperatorGrant, wantGrant) {
		t.Fatal("prepared grant shares mutable state with the input")
	}

	producer := &WorkProducer{identity: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, PrincipalID: "operator"}}
	got, err := childAdmissionGrant(producer, prepared.inner.cmd)
	if err != nil || !reflect.DeepEqual(got, wantGrant) {
		t.Fatalf("DAG admission did not receive its grant: grant=%+v err=%v", got, err)
	}

	var accepted map[string]json.RawMessage
	if err = json.Unmarshal(prepared.inner.acceptedJSON, &accepted); err != nil {
		t.Fatal(err)
	}
	if _, present := accepted["operator_grant"]; present {
		t.Fatal("accepted child JSON contains trusted operator grant")
	}
}
