package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedChildResultSelectsEachOperation(t *testing.T) {
	ctx := context.Background()
	s, child, parent := rehomeFixture(t)
	origin, originOp := seam.NewOpaqueID(), seam.NewOpaqueID()
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	registerWorkOrigin(origin, producer, 1, dispatchOrigin{kind: "child", operationID: originOp, target: child})
	t.Cleanup(func() { work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })
	var sources []seam.ChildResultSource
	for i, receipt := range []seam.OpaqueID{"receipt-c", "receipt-a", "receipt-b"} {
		cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: origin, Target: child, Sequence: uint64(i + 1)}
		accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()}, CommandID: cmd.CommandID,
			ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, ExpectedConversationGeneration: child.Generation,
			MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: receipt, State: seam.AcceptanceAccepted}
		workOrigin := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.ConversationID},
			Work: &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: originOp, InvocationID: seam.NewOpaqueID(), OriginKind: "child", Producer: producer}}
		sources = append(sources, seam.ChildResultSource{OperationID: accepted.OperationID, ReceiptID: receipt})
		raw, _ := json.Marshal(accepted)
		if _, err := s.transcriptFiles.AppendWorkAdmission(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), raw, workOrigin, cmd); err != nil {
			t.Fatal(err)
		}
		result, err := interruptedResultPayload(string(child.ConversationID), AdmissionLine{OperationID: string(accepted.OperationID), Generation: int64(child.Generation), Accepted: raw}, interruptedStop{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.transcriptFiles.AppendResult(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), result, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, archived := range []bool{false, true} {
		if archived {
			if err := s.transcriptFiles.moveToArchive(string(child.ConversationID)); err != nil {
				t.Fatal(err)
			}
		}
		for _, source := range sources {
			got, invocation, err := s.readColdChildProviderResult(ctx, origin, source)
			if err != nil || invocation == "" || got.OperationID != source.OperationID || got.ReceiptID != source.ReceiptID {
				t.Fatalf("archived=%v op=%s result=%s receipt=%s err=%v", archived, source.OperationID, got.OperationID, got.ReceiptID, err)
			}
		}
	}
}
