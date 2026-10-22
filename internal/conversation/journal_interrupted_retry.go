package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type syncedSettlement struct {
	found   bool
	stamp   time.Time
	working bool
}

// reuseSyncedSettlement makes an interrupted-settlement retry the same
// logical entry as an earlier attempt whose JSONL result line already synced.
// The line is fsynced before the settlement transaction commits; if that
// transaction then failed or the process stopped, the retry recomputes the
// result with a new envelope time and possibly a different observed cause
// (dispatch_not_in_flight in-process vs host_stopped_during_turn after a
// restart), which the transcript refuses ("has different input" / "conflicts
// with retry") on every later attempt. The first durable statement wins: the
// synced CreatedAt and typed error are reused on the result and receipt, so
// the retry reproduces the same lines. generation keys the result line.
// working reports whether the synced result carried a working sequence: an
// earlier build committed a first-round pair flat, and its retry must too.
func reuseSyncedSettlement(ctx context.Context, files *TranscriptFiles, result *seam.Result, receipt *seam.Receipt, generation int64) (syncedSettlement, error) {
	if files == nil {
		return syncedSettlement{}, nil
	}
	prior, _, found, err := files.FindResult(ctx, string(result.ConversationID), string(result.OperationID), generation)
	if err != nil {
		return syncedSettlement{}, fmt.Errorf("find synced interrupted result: %w", err)
	}
	if !found {
		return syncedSettlement{}, nil
	}
	var stored seam.Result
	if err := json.Unmarshal(prior, &stored); err != nil {
		return syncedSettlement{}, fmt.Errorf("decode synced interrupted result: %w", err)
	}
	if stored.OperationID != result.OperationID || stored.CreatedAt.IsZero() {
		return syncedSettlement{}, nil
	}
	stamp, observed, committed := stored.CreatedAt.UTC(), "", ""
	if result.Error != nil {
		observed = result.Error.UnderlyingCause.Type
	}
	result.CreatedAt, receipt.CreatedAt = stamp, stamp
	if stored.Error != nil {
		failure := *stored.Error
		result.Error, receipt.Error, committed = &failure, &failure, failure.UnderlyingCause.Type
	}
	slog.Default().Info("conversation.dispatch.interrupted_settlement_resumed", "module", "conversation",
		"operation_id", result.OperationID, "conversation_id", result.ConversationID, "generation", generation,
		"result_created_at", stamp.Format(time.RFC3339Nano), "committed_cause_type", committed, "observed_cause_type", observed,
		"synced_working_turns", stored.WorkingTurns != nil, "reason", "result_line_synced_by_earlier_attempt")
	return syncedSettlement{found: true, stamp: stamp, working: stored.WorkingTurns != nil}, nil
}

// interruptedAdmissionAttempts bounds how long a send waits (about 100ms per
// attempt) for the previous interrupted reply to be observed and settled.
const interruptedAdmissionAttempts = 50

// interruptedPendingError names why a send could not start: the conversation's
// previous reply stopped mid-turn and has not been closed out yet. The send
// is not admitted; the next send observes and retries the settlement again.
func interruptedPendingError(retry interruptedRetryError) error {
	message := "This conversation's previous reply stopped before it finished, and Gormlin could not close it out yet (" + retry.Cause + "). This message was not sent; send it again to retry."
	switch {
	case strings.HasPrefix(retry.Cause, "owner_observation_"):
		message = "Gormlin cannot yet confirm that the process that ran this conversation's previous reply has stopped (" + retry.Cause + "). This message was not sent; send it again to retry."
	case retry.Cause == "settlement_write_failed" || retry.Cause == "settlement_commit_failed":
		message = "Gormlin could not save the close-out of this conversation's interrupted reply (" + retry.Cause + "). This message was not sent; the log entry conversation.dispatch.interrupted_observation_pending names the exact cause."
	}
	return seam.TypedError{Code: seam.CodeLedgerBusy, Phase: seam.PhaseCommit,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: "interrupted_settlement_pending", Reason: retry.Cause}}
}
