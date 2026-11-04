package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxAdmissionSweepFiles bounds the transcript files one boot sweep reads.
const maxAdmissionSweepFiles = 20000

// SettleUnfinishedAdmissions closes every operation that has an admission line
// but no result line and no committed user message: the process stopped during
// that turn. Each gets a result line with outcome interrupted so the next boot
// sees it settled. inProcess names operations this process still owns; they
// are skipped. It returns the operations settled and the transcripts that
// could not be settled.
func (f *TranscriptFiles) SettleUnfinishedAdmissions(ctx context.Context, inProcess func(operationID string) bool) (settled, failed int, err error) {
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return 0, 0, fmt.Errorf("conversation: list transcripts for admission sweep: %w", err)
	}
	scanned := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return settled, failed, err
		}
		if scanned >= maxAdmissionSweepFiles {
			slog.Warn("admission sweep stopped at its transcript file bound", "effect", "unsettled admissions in older transcripts are not swept", "module", "conversation", "bound_files", maxAdmissionSweepFiles)
			break
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil {
			continue
		}
		scanned++
		hasAdmission, scanErr := f.hasLine(string(raw), func(l transcriptFileLine) bool { return l.Kind == "admission" })
		if scanErr == nil && hasAdmission {
			var n int
			n, scanErr = f.settleConversationAdmissions(ctx, string(raw), inProcess)
			settled += n
		}
		if scanErr != nil {
			failed++
			slog.Error("admission sweep failed for a transcript", "module", "conversation",
				"conversation_id", string(raw), "cause", scanErr.Error())
		}
	}
	return settled, failed, nil
}

func (f *TranscriptFiles) settleConversationAdmissions(ctx context.Context, conversationID string, inProcess func(string) bool) (int, error) {
	results, committed, admissions, err := f.TerminalResults(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	closed := map[string]bool{}
	for _, r := range results {
		closed[r.OperationID] = true
	}
	settled := 0
	for op, adm := range admissions {
		if closed[op] || committed[op] || inProcess(op) {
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
