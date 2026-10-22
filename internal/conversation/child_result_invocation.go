package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Child keeps its immutable admission coordinate. The source invocation can
// execute on a recorded successor; its accepted Target qualifies that source.
func readChildSourceInvocationTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, source seam.ChildResultSource) (workInvocationStored, error) {
	key, err := producerKey(producer.identity)
	if err != nil {
		return workInvocationStored{}, err
	}
	origin := evidence.Receipt.WorkOriginID
	stored, err := readExactWorkInvocationTx(ctx, q, key, origin, source.OperationID, producer.store.transcriptFiles)
	if err != nil {
		return stored, err
	}
	first, err := readWorkInvocationTx(ctx, q, key, origin)
	if err != nil {
		return stored, err
	}
	initial, selected := first.Invocation.Command.Target, stored.Invocation.Command.Target
	if initial.ConversationID != evidence.Receipt.Child.ConversationID || initial.StandingAgentID != evidence.Receipt.Child.StandingAgentID ||
		selected.StandingAgentID != initial.StandingAgentID || stored.Invocation.Accepted.OperationID != source.OperationID {
		return stored, admissionProtocol("child_result_provider_operation", "The source operation does not belong to this exact child work chain.")
	}
	return stored, nil
}
