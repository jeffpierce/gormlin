// W-native; no quarry provenance.
//
// writer_receipts.go is the Store's one answer to "who is writing" and "which
// receipt is theirs" (docs/contracts/palace-face-access.md sections 1 and 2).
//
//   - The Store reads the writer stamp from seam.WriterFrom(ctx) and nowhere
//     else. A missing stamp is recorded as WriterKindHostAPI with a warning
//     that names the path. It never defaults to a standing agent.
//   - Every receipt family keys on (principal, command_id) inside its existing
//     database/family scope through receiptKeyFor, the only encoder.
//   - A receipt stored before writer tracking sits under the bare command_id
//     and carries no Writer. A caller whose new key misses but whose
//     command_id matches such a receipt is refused, never assigned the legacy
//     receipt and never re-executed.
package palace

import (
	"context"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Worker kinds. Embedding and index workers are host housekeeping: they get a
// kind of their own so their derived commands key apart from every caller, and
// they never become a memory's UpdatedBy (EmbedMemory does not touch it).
const (
	WriterKindIndexWorker     = "index-worker"
	WriterKindAutoEmbedWorker = "auto-embed-worker"
)

// receiptKeyPrefix versions the composite key. The principal is length
// prefixed, so no (principal, command_id) pair can encode like another.
const receiptKeyPrefix = "w1:"

// writerStamp returns the stamp for one write. path names the Store method
// for the missing-stamp warning.
func (s *Store) writerStamp(ctx context.Context, path string) seam.WriterStamp {
	if ctx != nil {
		if stamp, ok := seam.WriterFrom(ctx); ok && stamp.Kind != "" {
			return stamp
		}
	}
	stamp := seam.WriterStamp{Kind: seam.WriterKindHostAPI}
	if s != nil && s.log != nil {
		s.log.Warn("palace write had no writer stamp", "module", "palace", "operation", "writer_stamp",
			"path", path, "decision", "recorded_host_api", "cause", "no_writer_on_context")
	}
	return stamp
}

// workerContext stamps a worker goroutine's context so its derived embed
// commands key under the worker, not under whoever started the run.
func workerContext(ctx context.Context, kind, operationID string) context.Context {
	return seam.WithWriter(ctx, seam.WriterStamp{Kind: kind, OperationID: operationID})
}

func stampPtr(stamp seam.WriterStamp) *seam.WriterStamp {
	copyStamp := stamp
	return &copyStamp
}

func clonePtrStamp(stamp *seam.WriterStamp) *seam.WriterStamp {
	if stamp == nil {
		return nil
	}
	return stampPtr(*stamp)
}

// receiptPrincipal is the principal half of a receipt key. A context-free
// route has no principal, so its kind stands in ("kind:memory-bank-gui"); that
// keeps two routes with one command_id apart without inventing an identity.
func receiptPrincipal(stamp seam.WriterStamp) string {
	if stamp.Principal != "" {
		return stamp.Principal
	}
	return "kind:" + stamp.Kind
}

// appendStampField frames a writer stamp for the backup structure digest, only
// when one is recorded. A nil stamp appends nothing, so legacy rows keep their
// old structure digests.
func appendStampField(buf []byte, name string, stamp *seam.WriterStamp) []byte {
	if stamp == nil {
		return buf
	}
	return appendField(buf, name, strings.Join([]string{stamp.Kind, stamp.Principal, stamp.OperationID,
		stamp.UsageAttemptID, stamp.Model, stamp.Route}, "\x1f"))
}

// storedPrincipal names a stored receipt's key principal for a log line.
func storedPrincipal(stamp *seam.WriterStamp) string {
	if stamp == nil {
		return ""
	}
	return receiptPrincipal(*stamp)
}

// receiptKeyFor is the one encoder of receipt keys. A nil writer is a legacy
// receipt and keeps its bare command_id.
func receiptKeyFor(stamp *seam.WriterStamp, commandID string) string {
	if stamp == nil {
		return commandID
	}
	principal := receiptPrincipal(*stamp)
	return receiptKeyPrefix + strconv.Itoa(len(principal)) + ":" + principal + ":" + commandID
}

type receiptLookup int

const (
	receiptMiss receiptLookup = iota
	receiptHit
	// receiptLegacy: no receipt under the caller's key, but a pre-tracking
	// receipt holds the same bare command_id.
	receiptLegacy
)

// lookupReceipt finds the caller's receipt in rows. writerOf reads a stored
// receipt's Writer: nil marks a legacy receipt.
func lookupReceipt[T any](rows map[string]T, caller seam.WriterStamp, commandID string, writerOf func(T) *seam.WriterStamp) (T, receiptLookup) {
	if receipt, ok := rows[receiptKeyFor(&caller, commandID)]; ok && writerOf(receipt) != nil {
		return receipt, receiptHit
	}
	if receipt, ok := rows[commandID]; ok && writerOf(receipt) == nil {
		return receipt, receiptLegacy
	}
	var zero T
	return zero, receiptMiss
}

// legacyReceiptRefusal is the plain refusal for a command_id that a
// pre-tracking receipt already holds.
func (s *Store) legacyReceiptRefusal(family, database, commandID string, caller seam.WriterStamp) error {
	if s != nil && s.log != nil {
		s.log.Warn("palace command refused: legacy receipt", "module", "palace", "receipt", true,
			"family", family, "database", database, "command_id", commandID,
			"principal", receiptPrincipal(caller), "writer_kind", caller.Kind, "operation_id", caller.OperationID,
			"decision", "refused", "cause", "legacy_receipt_without_writer")
	}
	return seam.TypedError{Code: seam.CodeCommitConflict, Phase: seam.PhaseReconciliation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "This command_id was used before writer tracking; use a new command_id.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: "legacy_receipt_without_writer", Message: "legacy_receipt_without_writer"}}
}

// writerDecision logs which writer a write ran under. On a replay, stored is
// the ORIGINAL stamp the receipt answers with, so a retry after a model change
// is visibly the original stamp, not the retrying caller's.
func (s *Store) writerDecision(operation, database, commandID string, caller seam.WriterStamp, stored *seam.WriterStamp) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", operation, "database", database, "command_id", commandID,
		"writer_kind", caller.Kind, "principal", receiptPrincipal(caller), "operation_id", caller.OperationID,
		"usage_attempt_id", caller.UsageAttemptID, "model", caller.Model, "route", caller.Route}
	decision := "stamped"
	if stored != nil {
		decision = "replayed_original_stamp"
		args = append(args, "stored_writer_kind", stored.Kind, "stored_principal", stored.Principal,
			"stored_operation_id", stored.OperationID, "stored_model", stored.Model)
	}
	s.log.Info("palace writer decision", append(args, "decision", decision)...)
}
