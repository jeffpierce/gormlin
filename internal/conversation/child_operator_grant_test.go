package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPrepareChildAdmissionKeepsGrantPrivate(t *testing.T) {
	parent := seam.ConversationCoordinate{
		ConversationID: "parent", HeadID: "parent-head", StandingAgentID: "parent-agent", Generation: 1,
	}
	tier := seam.ResolvedPermissionTier{Tier: seam.PermissionTierPlan, ConfigRevision: seam.ConfigRevisionInt(1)}
	grant := &seam.OperatorGrantSnapshot{
		PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID,
		PermissionTier: tier, PermissionCeiling: tier.Tier,
	}
	cmd := seam.ChildCreateCommand{
		CommandID: "child-command", ProducerRevision: 1, ExpectedConfigRevision: 1,
		Source: parent, Destination: parent, ChildStandingAgentID: "worker", OperatorGrant: grant,
		Binding: seam.WorkBindingIntent{
			ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
			VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential",
			CredentialSourceID: "source", BillingLaneID: "payer",
		},
	}
	prepared, err := prepareChildAdmission(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if got := prepared.cmd.OperatorGrant; got == grant || !reflect.DeepEqual(got, grant) {
		t.Fatal("prepared command must own a copy of the grant")
	}
	if bytes.Contains(prepared.acceptedJSON, []byte(`"operator_grant"`)) {
		t.Fatal("accepted command contains the host-only grant")
	}
}

func TestChildPermissionCapSurvivesProcessRestart(t *testing.T) {
	parent := os.Getenv("GORMLIN_CHILD_GRANT_HOME")
	stage := os.Getenv("GORMLIN_CHILD_GRANT_STAGE")
	if stage == "" {
		parent = t.TempDir()
		for _, step := range []string{"save", "restore"} {
			cmd := exec.Command(os.Args[0], "-test.run=^TestChildPermissionCapSurvivesProcessRestart$", "-test.count=1")
			cmd.Env = append(os.Environ(), "GORMLIN_CHILD_GRANT_HOME="+parent, "GORMLIN_CHILD_GRANT_STAGE="+step)
			hideWorkReplayProcess(cmd)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", step, err, output)
			}
		}
		return
	}
	ctx := context.Background()
	h, err := homes.Open(parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	if err = store.EnableTranscriptFiles(filepath.Join(parent, "transcripts")); err != nil {
		t.Fatal(err)
	}
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject} {
		id := seam.OpaqueID("child-" + tier)
		identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "parent-operation",
			ConversationID: "parent-conversation", StandingAgentID: "parent-agent", PrincipalID: "principal"}
		grant := &seam.OperatorGrantSnapshot{
			PrincipalID: identity.PrincipalID, ConversationID: identity.ConversationID, StandingAgentID: identity.StandingAgentID,
			PermissionTier:    seam.ResolvedPermissionTier{Tier: tier, ConfigRevision: seam.ConfigRevisionInt(1)},
			PermissionCeiling: tier, WorkspaceRoot: parent,
		}
		if stage == "save" {
			child := seam.ConversationCoordinate{ConversationID: id, HeadID: id + "-head", StandingAgentID: "helper", Generation: 1}
			parent := seam.ConversationCoordinate{ConversationID: identity.ConversationID, HeadID: "parent-head", StandingAgentID: identity.StandingAgentID, Generation: 1}
			producer, err := store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			producer.operatorGrant = grant
			inherited, err := childAdmissionGrant(producer, seam.ChildCreateCommand{})
			if err != nil {
				t.Fatal(err)
			}
			record := childOriginRecord{Admission: seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema,
				WorkOriginID: id, OperationID: id + "-operation", CommandID: id + "-command", ReceiptID: id + "-receipt",
				Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child,
				CreatedAt: time.Now().UTC(), OperatorGrant: inherited}}
			if err = store.saveChildOrigin(record); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err = store.LoadChildOrigins(); err != nil {
			t.Fatal(err)
		}
		origin, readErr := loadOriginForIdentity(ctx, identity, id)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, sequence := range []uint64{1, 2} {
			d := &WorkDispatch{producer: &WorkProducer{identity: identity}, command: seam.WorkDispatchCommand{Sequence: sequence, WorkOriginID: id, Target: origin.target}}
			prepared, prepareErr := d.prepared(origin)
			if prepareErr != nil || !reflect.DeepEqual(prepared.OperatorGrant, grant) {
				t.Fatalf("%s sequence %d lost the cap: grant=%+v error=%v", tier, sequence, prepared.OperatorGrant, prepareErr)
			}
			frozen, _, freezeErr := freezeWorkSend(prepared)
			if freezeErr != nil || !reflect.DeepEqual(frozen.OperatorGrant, grant) {
				t.Fatalf("pending send lost its grant: %v", freezeErr)
			}
			data, marshalErr := json.Marshal(prepared)
			var decoded seam.SendCommand
			if marshalErr != nil || json.Unmarshal(data, &decoded) != nil || decoded.OperatorGrant != nil {
				t.Fatal("the grant is not private host input")
			}
		}
	}
}
