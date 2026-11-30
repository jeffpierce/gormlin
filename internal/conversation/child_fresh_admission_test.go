package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFreshChildAdmissionAndRestoreQualification(t *testing.T) {
	for _, mode := range []string{"ordinary", "owned", "failed_owned"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, parent, other := rehomeFixture(t)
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
			wrong := cmd
			wrong.Source, wrong.Destination = other, other
			if _, err := s.AdmitExecutableSelectionChild(ctx, producer, wrong, &binding, nil); admissionErrorCause(err) != "child_parent_scope" {
				t.Fatalf("wrong parent admission: %v", err)
			}
			files, err := settledFiles()
			if err != nil {
				t.Fatal(err)
			}
			advance := func(p seam.ConversationCoordinate) seam.ConversationCoordinate {
				t.Helper()
				op, command, message, receipt := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
				response := seam.TextContent("advance the parent")
				content, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op, Causal: seam.Causal{CommandID: command}},
					ConversationID: p.ConversationID, StandingAgentID: p.StandingAgentID, MessageID: message,
					Outcome: seam.OutcomeCompleted, ReceiptID: receipt, Response: &response})
				if err != nil {
					t.Fatal(err)
				}
				commit, err := CommitCompleted(ctx, s.homes, nil, CommitRequest{
					ConversationID: string(p.ConversationID), ExpectedGeneration: int64(p.Generation), OperationID: string(op), CommandID: string(command),
					UserMessage: Message{MessageID: string(message), Content: content}, AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: content},
					Result: raw, ReceiptID: string(receipt), TranscriptFiles: files})
				if err != nil {
					t.Fatal(err)
				}
				p.HeadID, p.Generation = seam.OpaqueID(commit.NewHead.HeadID), int(commit.NewHead.Generation)
				return p
			}
			live := advance(parent)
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
			if admission.Source != live || admission.Destination != live {
				t.Fatalf("child parent = %+v / %+v, want %+v", admission.Source, admission.Destination, live)
			}
			meta, err := readConversationMeta(ctx, admission.Child.ConversationID)
			if err != nil || meta.ParentID != string(live.ConversationID) || meta.BranchHeadID != string(live.HeadID) {
				t.Fatalf("child lineage = %+v, %v", meta, err)
			}
			advance(live)
			replay, replayErr := s.admitChildPrepared(ctx, producer, prepared, &binding, nil)
			if replayErr != nil || !reflect.DeepEqual(replay, admission) {
				t.Fatalf("replay = %+v, %v, want original admission %+v", replay, replayErr, admission)
			}
			if mode == "failed_owned" {
				work.mu.Lock()
				_, enrolled := work.enrollments[admission.WorkOriginID]
				work.mu.Unlock()
				if enrolled {
					t.Fatal("replay enrolled a previously inactive child")
				}
			}
			otherBinding := binding
			otherBinding.AccountID = "different-parent-account"
			if _, err := s.admitChildPrepared(ctx, producer, prepared, &otherBinding, nil); admissionErrorCause(err) != "child_command_changed" {
				t.Fatalf("changed parent selection replay: %v", err)
			}
			children, err := s.childOriginList()
			if err != nil || len(children) != 1 || children[0].Command.Source != parent || children[0].Command.Destination != parent {
				t.Fatalf("expected one child retaining the original command, got %d: %v", len(children), err)
			}
			if mode == "failed_owned" {
				return
			}
			if mode == "ordinary" {
				record, ok, err := s.childOrigin(admission.WorkOriginID)
				if err != nil || !ok {
					t.Fatalf("origin available=%v err=%v", ok, err)
				}
				if _, err = s.restoreChildAssignment(ctx, record); err != nil {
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
