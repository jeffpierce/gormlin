package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedWorkResultPagePreservesSources(t *testing.T) {
	ctx := context.Background()
	s, child, parent := rehomeFixture(t)
	origin, originOp := seam.NewOpaqueID(), seam.NewOpaqueID()
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	registerWorkOrigin(origin, producer, 1, dispatchOrigin{kind: "child", operationID: originOp, target: child})
	t.Cleanup(func() { work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })
	for i, receipt := range []seam.OpaqueID{"receipt-c", "receipt-a", "receipt-b"} {
		cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: origin, Target: child, Sequence: uint64(i + 1)}
		accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()}, CommandID: cmd.CommandID,
			ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, ExpectedConversationGeneration: child.Generation,
			MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: receipt, State: seam.AcceptanceAccepted}
		workOrigin := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.ConversationID},
			Work: &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: originOp, InvocationID: seam.NewOpaqueID(), OriginKind: "child", Producer: producer}}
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
		after := ""
		for i, receipt := range []string{"receipt-a", "receipt-b", "receipt-c"} {
			page, _, err := s.scanRetainedWorkResults(ctx, origin, producer, after, 1)
			if err != nil || len(page.Sources) != 1 || page.Sources[0].CommandID == "" || string(page.Sources[0].Source.Source.ReceiptID) != receipt || page.HasMore != (i < 2) {
				t.Fatalf("archived=%v page=%d got=%+v err=%v", archived, i, page, err)
			}
			after = page.Sources[0].Source.Key
		}
	}
}
