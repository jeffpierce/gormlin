package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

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
			page, err := s.scanRetainedWorkResults(ctx, origin, producer, after, 1)
			if err != nil || len(page.Sources) != 1 || page.Sources[0].CommandID == "" || string(page.Sources[0].Source.Source.ReceiptID) != receipt || page.HasMore != (i < 2) {
				t.Fatalf("archived=%v page=%d got=%+v err=%v", archived, i, page, err)
			}
			after = page.Sources[0].Source.Key
		}
	}
}

func TestRetainedWorkResultPageLargeResult(t *testing.T) {
	ctx := context.Background()
	s, child, parent := rehomeFixture(t)
	origin, originOp := seam.NewOpaqueID(), seam.NewOpaqueID()
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	registerWorkOrigin(origin, producer, 1, dispatchOrigin{kind: "child", operationID: originOp, target: child})
	t.Cleanup(func() { work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })

	cmd, accepted := appendResultPageAdmission(t, ctx, s, child, origin, originOp, producer, "receipt-large")
	response := seam.TextContent(strings.Repeat("x", 1<<20))
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID,
		Causal: seam.Causal{CommandID: cmd.CommandID}, CreatedAt: time.Now().UTC()},
		ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, MessageID: accepted.MessageID,
		MessageGeneration: accepted.MessageGeneration, ReceiptID: accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendResult(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), raw, nil, nil); err != nil {
		t.Fatal(err)
	}
	page, err := s.scanRetainedWorkResults(ctx, origin, producer, "", 1)
	if err != nil || len(page.Sources) != 1 || string(page.Sources[0].Source.Source.ReceiptID) != "receipt-large" || page.HasMore {
		t.Fatalf("large result page=%+v err=%v", page, err)
	}
}

func TestRetainedWorkResultPageRefusesTornTail(t *testing.T) {
	ctx := context.Background()
	s, child, parent := rehomeFixture(t)
	origin, originOp := seam.NewOpaqueID(), seam.NewOpaqueID()
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	registerWorkOrigin(origin, producer, 1, dispatchOrigin{kind: "child", operationID: originOp, target: child})
	t.Cleanup(func() { work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })
	_, accepted := appendResultPageAdmission(t, ctx, s, child, origin, originOp, producer, "receipt-torn")
	result, err := interruptedResultPayload(string(child.ConversationID), AdmissionLine{OperationID: string(accepted.OperationID), Generation: int64(child.Generation), Accepted: mustJSON(t, accepted)}, interruptedStop{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendResult(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), result, nil, nil); err != nil {
		t.Fatal(err)
	}
	path, _, err := s.transcriptFiles.path(string(child.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.Write([]byte(`{"partial":`))
	closeErr := f.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		t.Fatal(err)
	}
	err = s.scanResultPageConversation(ctx, child.ConversationID, origin, producer, originOp, true, func(retainedWorkResultSource) error { return nil })
	var indexed *transcriptIndexError
	if !errors.As(err, &indexed) || indexed.Cause != transcriptIndexTailIncomplete {
		t.Fatalf("torn tail error=%v, want %s", err, transcriptIndexTailIncomplete)
	}
}

func appendResultPageAdmission(t *testing.T, ctx context.Context, s *Store, child seam.ConversationCoordinate, origin, originOp seam.OpaqueID, producer seam.WorkProducerIdentity, receipt seam.OpaqueID) (seam.WorkDispatchCommand, seam.Accepted) {
	t.Helper()
	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: origin, Target: child, Sequence: 1}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()}, CommandID: cmd.CommandID,
		ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, ExpectedConversationGeneration: child.Generation,
		MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: receipt, State: seam.AcceptanceAccepted}
	workOrigin := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.ConversationID},
		Work: &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: originOp, InvocationID: seam.NewOpaqueID(), OriginKind: "child", Producer: producer}}
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendWorkAdmission(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), raw, workOrigin, cmd); err != nil {
		t.Fatal(err)
	}
	return cmd, accepted
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
