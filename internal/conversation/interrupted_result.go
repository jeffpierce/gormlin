package conversation

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn whose admission line has no result line after it was cut off by an
// earlier process: Gormlin stopped while it ran. Nothing is written for it at
// boot. The readers that show or report an operation's outcome treat it as
// interrupted, with this result built from its admission (the policy hold
// rebuild still writes one, naming the stop, for a held turn).
func interruptedResultPayload(conversationID string, adm AdmissionLine, stop interruptedStop) (json.RawMessage, error) {
	cause := seam.UnderlyingCause{Source: "conversation.restart", Type: "host_stopped_during_turn",
		Message: "Gormlin stopped while this reply was in progress."}
	if stop.Type != "" {
		cause = seam.UnderlyingCause{Source: "conversation.restart", Type: stop.Type, Message: stop.Message}
	}
	var accepted seam.Accepted
	if err := json.Unmarshal(adm.Accepted, &accepted); err != nil {
		return nil, fmt.Errorf("decode admission payload of operation %s: %w", adm.OperationID, err)
	}
	now := time.Now().UTC()
	return json.Marshal(seam.Result{
		Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID, TraceID: accepted.TraceID,
			Causal: seam.Causal{CommandID: accepted.CommandID}, CreatedAt: now},
		StandingAgentID: accepted.StandingAgentID, ConversationID: seam.OpaqueID(conversationID), MessageID: accepted.MessageID,
		MessageGeneration: accepted.MessageGeneration, Outcome: seam.OutcomeInterrupted,
		ConversationHeadID: accepted.ConversationHeadID, ConversationGeneration: int(adm.Generation), ReceiptID: accepted.ReceiptID,
		Error: &seam.TypedError{Code: seam.CodeStreamTerminalLost, Phase: seam.PhaseReconciliation,
			Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
			Presentation: seam.PresentationUserAction, Message: "Gormlin stopped during this turn.",
			UnderlyingCause: cause},
	})
}

// cutOffAdmission reports whether line, at index in the lines summary folded,
// is the admission of a turn that was cut off: the first admission line of an
// operation this process did not admit, with no result line after it, read
// where a result would be seen (the lines reach the end of the file, or a
// later turn's admission follows: turns of a conversation run one at a time).
func cutOffAdmission(line transcriptFileLine, index int, summary *summaryFold, resultWouldShow bool) bool {
	if line.Kind != "admission" || !resultWouldShow || summary.closed[line.OperationID] {
		return false
	}
	if first, found := summary.admissionLine[line.OperationID]; !found || first != index {
		return false
	}
	return !admittedByThisProcess(line.OperationID)
}

// cutOffResultLine is the result line a cut-off admission stands for, at the
// admission's place in the file.
func cutOffResultLine(conversationID string, admission transcriptFileLine) (transcriptFileLine, error) {
	payload, err := interruptedResultPayload(conversationID, AdmissionLine{EntryID: admission.EntryID, OperationID: admission.OperationID,
		Generation: admission.ConversationGeneration, Accepted: admission.Accepted, At: admission.At}, interruptedStop{})
	if err != nil {
		return transcriptFileLine{}, err
	}
	line := admission
	line.Kind, line.Result, line.Accepted = "result", payload, nil
	return line, nil
}

// admittedByThisProcess reports whether this process admitted the operation:
// one it did not admit, with an admission line and no result line, was cut off
// by an earlier process.
func admittedByThisProcess(operationID string) bool {
	_, ok := dispatchIntentFor(operationID)
	return ok
}
