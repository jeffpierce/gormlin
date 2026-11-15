package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFreshChildAdmissionAndRestoreQualification(t *testing.T) {
	for _, mode := range []string{"ordinary", "owned", "failed_owned"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, parent, _ := rehomeFixture(t)
			oldAuthority := hub.standingAuthority()
			hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
			t.Cleanup(func() { hub.setAuthority(oldAuthority) })
			s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
			identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
			producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
			cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture", Input: seam.TextContent("fixture")}
			prepared, err := prepareChildAdmission(cmd)
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("synthetic owner failure")
			if mode != "ordinary" {
				prepared.owner = &ChildAdmissionOwner{Retain: func(seam.ChildAdmission) error { return nil }, Activate: func(publish func() error) error {
					if mode == "failed_owned" {
						return failure
					}
					return publish()
				}}
			}
			admission, err := s.admitChildPrepared(ctx, producer, prepared, &binding, nil)
			if mode == "failed_owned" {
				if !errors.Is(err, failure) {
					t.Fatalf("failure = %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			work.mu.Lock()
			fresh, candidate := work.freshOrigins[admission.WorkOriginID], work.freshCandidates[admission.WorkOriginID]
			work.mu.Unlock()
			if candidate != nil || (mode == "failed_owned" && fresh != "") || (mode != "failed_owned" && fresh != admission.OperationID) {
				t.Fatalf("fresh=%s candidate=%v admission=%s", fresh, candidate != nil, admission.OperationID)
			}
			if mode == "failed_owned" {
				return
			}
			if mode == "ordinary" {
				record, ok, err := s.childOrigin(admission.WorkOriginID)
				if err != nil || !ok {
					t.Fatalf("origin available=%v err=%v", ok, err)
				}
				if err = s.restoreChildAssignment(ctx, record); err != nil {
					t.Fatal(err)
				}
			} else {
				job, _, err := s.homes.Jobs.ReadRetained(string(admission.WorkOriginID))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.JobRestored(job); err != nil {
					t.Fatal(err)
				}
			}
			work.mu.Lock()
			fresh = work.freshOrigins[admission.WorkOriginID]
			work.mu.Unlock()
			if fresh != "" {
				t.Fatal("retained restore left fresh authorization")
			}
		})
	}
}
