package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRootlessLegacyAssignmentOverridesOrdinaryClassification(t *testing.T) {
	ctx := context.Background()
	store, _, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	if _, err := store.transcriptFiles.AppendResult(ctx, string(id), "legacy-turn", 0,
		json.RawMessage(`{"standing_agent_id":"legacy-agent","conversation_head_id":"legacy-head"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedConversationGrant(ctx, id); grant != nil || delegated || err != nil {
		t.Fatalf("ordinary rootless classification: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
	// A known older assignment for this exact coordinate must win over
	// ordinary behavior, even while the operator has its chat open.
	child := seam.ConversationCoordinate{ConversationID: id, StandingAgentID: "legacy-agent", HeadID: "legacy-head"}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(),
		CommandID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Child: child, ProducerRevision: 1, CreatedAt: time.Now().UTC(),
		Producer: seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "old-parent-operation",
			PrincipalID: endpoint.PrincipalID, StandingAgentID: "old-parent-agent", ConversationID: "old-parent"}}
	if err := store.saveChildOrigin(childOriginRecord{Admission: admission}); err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedConversationGrant(ctx, id); grant != nil || !delegated || err != nil {
		t.Fatalf("known child missing its grant: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
}

func TestLegacyGrantSkipsLargeFirstResult(t *testing.T) {
	ctx := context.Background()
	store, _, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	body := json.RawMessage(`{"standing_agent_id":"legacy-agent","conversation_head_id":"legacy-head","tool_output":"` + strings.Repeat("x", 160<<10) + `"}`)
	if _, err := store.transcriptFiles.AppendResult(ctx, string(id), "legacy-turn", 0, body, nil, nil); err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedConversationGrant(ctx, id); grant != nil || delegated || err != nil {
		t.Fatalf("oversized first result: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
}

func TestLegacyChildAdmissionAloneMarksDelegation(t *testing.T) {
	ctx := context.Background()
	store, _, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	if _, err := store.transcriptFiles.AppendAdmission(ctx, string(id), "child-first-turn", 0, json.RawMessage(`{}`),
		seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child", WorkOriginID: "old-child"}}); err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedConversationGrant(ctx, id); grant != nil || !delegated || err != nil {
		t.Fatalf("old work origin lost delegation: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
}

func TestUnavailableGrantTranscriptNamesAReadFailure(t *testing.T) {
	store, _, _ := rehomeFixture(t)
	_, _, err := store.ReadDelegatedConversationGrant(context.Background(), seam.NewOpaqueID())
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "conversation_grant_transcript_unavailable" ||
		typed.Retryability != seam.RetryExplicitPolicyOnly || typed.Resumption != seam.ResumptionManual {
		t.Fatalf("missing transcript = %#v", err)
	}
}

func TestLegacyGrantLetsHostAndMixedInboxStart(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		name := "host only"
		if mixed {
			name = "operator and host"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, _, _ := rehomeFixture(t)
			endpoint, err := s.OpenEndpoint(ctx, "desktop")
			if err != nil {
				t.Fatal(err)
			}
			target := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "legacy-agent", HeadID: "legacy-head"}
			body := json.RawMessage(`{"standing_agent_id":"legacy-agent","conversation_head_id":"legacy-head","tool_output":"` + strings.Repeat("x", 160<<10) + `"}`)
			if _, err = s.transcriptFiles.AppendResult(ctx, string(target.ConversationID), "legacy-turn", 0, body, nil, nil); err != nil {
				t.Fatal(err)
			}
			attach, err := openAttachment(ctx, endpoint, target.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			coord := seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: target.ConversationID, AttachmentID: attach.AttachmentID, AttachmentRevision: attach.Revision}
			binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
			producer, err := s.NewWorkProducer(ctx, seam.WorkProducerIdentity{Kind: "test.legacy", ResourceID: "host-wake", PrincipalID: endpoint.PrincipalID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID},
				func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: target, Destination: target,
				ExpectedConfigRevision: 1, Input: seam.TextContent("A host wake"), Binding: seam.WorkBindingIntent{ModelBindingID: binding.ModelBindingID, AccountID: binding.AccountID,
					RouteInstanceID: binding.RouteInstanceID, RouteTypeID: binding.RouteTypeID, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}})
			if err != nil {
				t.Fatal(err)
			}
			sink := &sendWaitSink{watch: map[string]chan string{"message: inbox next turn started": make(chan string, 1)}}
			a := message.New(message.Config{Store: s, Journal: s, Adapters: map[seam.OpaqueID]seam.ProviderAdapter{"binding": &stopWitnessAdapter{}},
				Resolvers: map[seam.OpaqueID]seam.CredentialResolver{"binding": sendWaitResolver{}}, Catalog: message.Catalog{"binding": binding},
				Classifier: stopWitnessClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1), Logger: slog.New(sendWaitLog{sink: sink}),
				CaptureOperatorGrant: func(_ context.Context, grant seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error) {
					return &grant, nil
				},
				CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil }})
			t.Cleanup(a.Close)
			s.SetAgentActivityReader(a)
			want := "item_count=1"
			if mixed {
				want = "item_count=2"
				if _, err = a.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("An operator message"), Mode: "accumulate", FallbackBinding: &binding}); err != nil {
					t.Fatal(err)
				}
			} else {
				if err = a.ResumePendingInbox(ctx, endpoint); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case line := <-sink.watch["message: inbox next turn started"]:
				if !strings.Contains(line, want) || !strings.Contains(line, string(wake.WorkOriginID)) {
					t.Fatalf("wrong batch: %s", line)
				}
			case <-time.After(4 * time.Second):
				t.Fatalf("legacy inbox did not start:\n%s", sink.text())
			}
		})
	}
}
