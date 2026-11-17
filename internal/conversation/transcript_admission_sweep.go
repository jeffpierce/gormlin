package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SettleUnfinishedAdmissions closes every operation that has an admission line
// but no result line: the process stopped during
// that turn. Each gets a result line with outcome interrupted so the next boot
// sees it settled. inProcess names operations this process still owns; they
// are skipped. Only a transcript whose summary names such an operation is
// opened. It returns the operations settled and the transcripts that could
// not be settled.
func (f *TranscriptFiles) SettleUnfinishedAdmissions(ctx context.Context, inProcess func(operationID string) bool) (settled, failed int, err error) {
	entries, err := f.summaries(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("conversation: list transcripts for admission sweep: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return settled, failed, err
		}
		var scanErr error
		if entry.sum.Unreadable != "" {
			scanErr = errors.New(entry.sum.Unreadable)
		} else if unfinishedOutsideProcess(entry.sum.OpenAdmissions, inProcess) {
			f.noteOpened(entry.id, "interrupted_turn")
			var n int
			n, scanErr = f.settleConversationAdmissions(ctx, entry.id, inProcess)
			settled += n
		}
		if scanErr != nil {
			failed++
			slog.Error("admission sweep failed for a transcript", "module", "conversation",
				"conversation_id", entry.id, "cause", scanErr.Error())
		}
	}
	return settled, failed, nil
}

// unfinishedOutsideProcess reports an admitted operation with no result that
// this process does not own.
func unfinishedOutsideProcess(open []string, inProcess func(string) bool) bool {
	for _, op := range open {
		if inProcess == nil || !inProcess(op) {
			return true
		}
	}
	return false
}

func (f *TranscriptFiles) settleConversationAdmissions(ctx context.Context, conversationID string, inProcess func(string) bool) (int, error) {
	results, _, admissions, err := f.TerminalResults(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	closed := map[string]bool{}
	for _, r := range results {
		closed[r.OperationID] = true
	}
	settled := 0
	for op, adm := range admissions {
		if closed[op] || (inProcess != nil && inProcess(op)) {
			continue
		}
		payload, err := interruptedResultPayload(conversationID, adm, interruptedStop{})
		if err != nil {
			return settled, err
		}
		if _, err = f.AppendResult(ctx, conversationID, op, adm.Generation, payload, nil, nil); err != nil {
			return settled, err
		}
		settled++
	}
	return settled, nil
}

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
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
			Presentation: seam.PresentationUserAction, Message: "Gormlin stopped during this turn.",
			UnderlyingCause: cause},
	})
}
