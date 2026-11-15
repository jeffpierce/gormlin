package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedWorkDecisionPageOrdersAndScopes(t *testing.T) {
	ctx := context.Background()
	s, child, other := rehomeFixture(t)
	origin := seam.NewOpaqueID()
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", StandingAgentID: other.StandingAgentID, ConversationID: other.ConversationID}
	registerWorkOrigin(origin, producer, 1, dispatchOrigin{kind: "child", operationID: seam.NewOpaqueID(), target: child})
	t.Cleanup(func() { work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })
	for _, receipt := range []seam.OpaqueID{"receipt-c", "receipt-a", "receipt-b"} {
		cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: origin, Target: child}
		obs := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()},
			CommandID: cmd.CommandID, ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID,
			State: seam.AcceptanceRejected, Error: &seam.TypedError{Code: seam.CodeConfigInvalid}}
		d := seam.WorkAdmissionDecision{SchemaVersion: seam.WorkAdmissionDecisionSchema, DecisionID: seam.NewOpaqueID(), ReceiptID: receipt,
			WorkOriginID: origin, Command: cmd, Observation: obs, Outcome: seam.OutcomeFailed, CreatedAt: time.Now().UTC()}
		if err := s.transcriptFiles.appendWorkDecision(ctx, string(child.ConversationID), producer, d); err != nil {
			t.Fatal(err)
		}
	}
	// An unattributed legacy GUI admission outside the child lineage is not
	// evidence that this child's invocation is missing.
	raw := []byte(`{"command_id":"unrelated"}`)
	if _, err := s.transcriptFiles.AppendAdmission(ctx, string(other.ConversationID), "unrelated-op", 1, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	after := ""
	for i, receipt := range []string{"receipt-a", "receipt-b", "receipt-c"} {
		page, version, err := s.scanRetainedWorkDecisions(ctx, origin, producer, after, 1)
		if err != nil || len(page.Sources) != 1 || string(page.Sources[0].Source.ReceiptID) != receipt || page.HasMore != (i < 2) || page.HasAdmission || page.AdmissionUnknown {
			t.Fatalf("page %d: %+v version=%d err=%v", i, page, version, err)
		}
		after = page.Sources[0].Key
	}
	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: origin, Target: child}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()}, CommandID: cmd.CommandID,
		ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, ExpectedConversationGeneration: child.Generation,
		MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted}
	workOrigin := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.ConversationID},
		Work: &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: seam.NewOpaqueID(), InvocationID: seam.NewOpaqueID(), Producer: producer}}
	rawAccepted, _ := json.Marshal(accepted)
	if _, err := s.transcriptFiles.AppendWorkAdmission(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), rawAccepted, workOrigin, cmd); err != nil {
		t.Fatal(err)
	}
	page, _, err := s.scanRetainedWorkDecisions(ctx, origin, producer, "", 1)
	if err != nil || !page.HasAdmission || !page.HasUnfinishedAdmission || page.HasFinishedAdmission || page.AdmissionUnknown {
		t.Fatalf("unfinished admission: %+v err=%v", page, err)
	}
	result, err := interruptedResultPayload(string(child.ConversationID), AdmissionLine{OperationID: string(accepted.OperationID), Generation: int64(child.Generation), Accepted: rawAccepted}, interruptedStop{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendResult(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), result, nil, nil); err != nil {
		t.Fatal(err)
	}
	page, _, err = s.scanRetainedWorkDecisions(ctx, origin, producer, "", 1)
	if err != nil || !page.HasAdmission || page.HasUnfinishedAdmission || !page.HasFinishedAdmission || page.AdmissionUnknown {
		t.Fatalf("finished admission: %+v err=%v", page, err)
	}
}
