package bridge

// route_palace_backup.go — the three bridge verbs
// contracts/catalog/palace-backup.v1.md names as consumers: "Commands:
// gormlin.palace.backup.mutate.v1 with actions `backup`, `restore`, `rehearse`.
// Queries: gormlin.palace.backup.list.v1 and gormlin.palace.backup.verify.v1."
//
// W-native; no quarry provenance, and there is nothing to reference: the quarry
// had no bridge verb for backup, no receipt, no command identity and no idempotent
// replay for it at all.
//
// FOUR RULES DECIDE THE SHAPE OF THIS FILE.
//
//   - THE MUTATION IS A COMMAND AND THE TWO READS ARE QUERIES. mutate is
//     registered for KindCommand and never KindQuery; list and verify are
//     registered for KindQuery and never KindCommand. The allowlist enforces that
//     before any route sees the envelope, so a query-shaped restore is refused at
//     admission rather than by a route that would have to guess whether bytes were
//     meant to move. The mutation rides seam.LaneCommand; the reads ride the
//     diagnostic lane.
//   - THE READ HALF AND THE WRITE HALF ARE ONE DEPS FIELD, unlike crosslink's two.
//     The contract is explicit that there is one authority here — "The Store
//     implements the service directly at compile time; no second writer, no
//     alternate copier, no SQLite mirror of any artifact or receipt" — so splitting
//     the field would model an authority split that does not exist.
//   - THIS EDGE VALIDATES SHAPE ONLY: the request bound, unknown fields and
//     trailing JSON. The per-action field partition, the 1..64 catalogued
//     databases, the absolute outside-the-store-root empty target directory, the
//     512 MiB artifact bound, the 3-attempt re-acquire, the replay rule and the two
//     digests are all stated once by internal/palace under that contract, and its
//     typed code and cause are what reach the page. Note the consequence: the
//     boundary decodes into seam.PalaceBackupMutation, which carries every action's
//     fields, so the per-action refusal is the backup leaf's
//     (validBackupMutation's) and not this file's — one definition of "a restore may
//     not name databases", not two.
//   - A FAILED VERIFY IS A SUCCESSFUL REPLY, NOT A REFUSAL. "A verified backup
//     receipt is what palace-authority-maintenance.v1.md's repair gate names, so the
//     receipt's verify outcome is the field that gate reads and a failed verify makes
//     the receipt unusable as an assurance rather than merely annotated." The two
//     bad outcomes — the backup failed, or the backup was taken and is not
//     trustworthy — must stay distinguishable on the wire, so a mismatched digest
//     arrives as a reply with ok=false, its cause and its mismatch keys, and only a
//     transport or decode failure is an error reply.
//
// cause_type (contracts/catalog/wire-contract.v1.md, "Refusal cause vocabulary"):
// this boundary classifies the refusals IT owns — a malformed payload is
// malformed-request, an unwired capability is capability-not-wired — and for a
// service refusal it uses replyTypedError, which prefers the producer's own
// classification. Nothing here composes a cause from the backup leaf's free-text
// underlying_cause.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// SchemaPalaceBackupMutate is the contract's ONE backup command, carrying
	// actions backup, restore and rehearse in its own `action` field. It is
	// registered for KindCommand and deliberately not for KindQuery.
	SchemaPalaceBackupMutate = "gormlin.palace.backup.mutate.v1"
	// SchemaPalaceBackupList reports each recorded set; it never implies a fresh
	// verification.
	SchemaPalaceBackupList = "gormlin.palace.backup.list.v1"
	// SchemaPalaceBackupVerify re-runs the decode and digest comparison against an
	// existing set and writes nothing to either path.
	SchemaPalaceBackupVerify = "gormlin.palace.backup.verify.v1"
)

func init() {
	schemaTable[KindCommand][SchemaPalaceBackupMutate] = struct{}{}
	schemaTable[KindReply][SchemaPalaceBackupMutate] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceBackupList] = struct{}{}
	schemaTable[KindReply][SchemaPalaceBackupList] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceBackupVerify] = struct{}{}
	schemaTable[KindReply][SchemaPalaceBackupVerify] = struct{}{}
}

// backupRequestBound is the shape bound for every backup payload. The largest is a
// mutation naming 64 database names plus an expected_generation digest per name, so
// 32 KiB is generous for that and small enough that a blob is refused before it is
// parsed.
const backupRequestBound = 32 << 10

// The two budgets. A backup or rehearsal copies up to 512 MiB per artifact, decodes
// every one of them, and a rehearsal reconstructs the set twice, so the command
// budget is long; both reads are a ledger walk plus (for verify) one set decode. The
// copy and the decode never run under the Store mutex (the contract's Backup
// section), so a long backup cannot block chat, mutation, cancellation or
// diagnostics — the budget bounds the lane slot, not the store.
const (
	palaceBackupCommandBudget = 30 * time.Minute
	palaceBackupQueryBudget   = 5 * time.Minute
)

// decodePalaceBackupWire is strict decoding at the boundary: request bound first,
// then unknown fields, then trailing JSON. surface names the verb so the refusal an
// operator reads says which request was rejected. It decodes into the seam shape
// whole and checks no field against any other, which is what keeps the per-action
// partition a single definition in internal/palace.
func decodePalaceBackupWire(raw []byte, target any, surface string) error {
	if len(raw) > backupRequestBound {
		return errors.New("Palace " + surface + " request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace " + surface + " request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace " + surface + " request contains trailing JSON.")
	}
	return nil
}

// routePalaceBackupMutate serves the one command. A cancelled commit with no
// receipt is the ambiguity command_id exists to resolve, and the caller needs the
// receipt to retry against, which is why the budget is generous rather than tight.
func (r *Router) routePalaceBackupMutate(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceBackup == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank backup is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, palaceBackupCommandBudget)
		defer cancel()
		var request seam.PalaceBackupMutation
		if err := decodePalaceBackupWire(env.Payload, &request, "backup command"); err != nil {
			r.refusePalaceBackupWire(env, err, log)
			return
		}
		receipt, err := r.dispatchPalaceBackup(ctx, deps, request)
		if err != nil {
			r.refusePalaceBackupWire(env, err, log)
			return
		}
		// The receipt's own fields, none recomputed. verify_ok and replayed are the
		// two an operator reads first: the first decides whether this receipt can
		// gate a repair, and the second says whether any bytes moved at all.
		log.Info("bridge: Palace backup command completed", "schema", env.SchemaVersion,
			"command_id", receipt.CommandID, "action", receipt.Action, "set_id", receipt.SetID,
			"databases", len(receipt.Databases), "artifacts", len(receipt.Artifacts),
			"byte_digest", receipt.ByteDigest, "structure_digest", receipt.StructureDigest,
			"verify_ok", receipt.VerifyOK, "verify_cause", receipt.VerifyCause,
			"mismatch_keys", len(receipt.MismatchKeys), "target_path", receipt.TargetPath,
			"replayed", receipt.Replayed)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, receipt)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// dispatchPalaceBackup picks the action's method. An unrecognized action is this
// boundary's own refusal — it cannot be handed to a method — and is the one
// semantic check here, because the seam's envelope has no method to dispatch an
// unknown verb to. Everything about the action's FIELDS stays the backup leaf's.
func (r *Router) dispatchPalaceBackup(ctx context.Context, deps Deps,
	request seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	switch request.Action {
	case "backup":
		return deps.PalaceBackup.Backup(ctx, request)
	case "restore":
		return deps.PalaceBackup.Restore(ctx, request)
	case "rehearse":
		return deps.PalaceBackup.Rehearse(ctx, request)
	default:
		return seam.PalaceBackupReceipt{}, errors.New("Palace backup action must be backup, restore or rehearse.")
	}
}

// routePalaceBackupRead serves list and verify. They share one route because they
// share one service and one lane; both write nothing to either path.
func (r *Router) routePalaceBackupRead(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceBackup == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank backup reads are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	verify := env.SchemaVersion == SchemaPalaceBackupVerify
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, palaceBackupQueryBudget)
		defer cancel()
		var body any
		var err error
		if verify {
			var query seam.PalaceBackupVerifyQuery
			if err = decodePalaceBackupWire(env.Payload, &query, "backup verify"); err == nil {
				body, err = deps.PalaceBackup.VerifyBackup(ctx, query)
			}
		} else {
			var query seam.PalaceBackupListQuery
			if err = decodePalaceBackupWire(env.Payload, &query, "backup list"); err == nil {
				body, err = deps.PalaceBackup.ListBackups(ctx, query)
			}
		}
		if err != nil {
			r.refusePalaceBackupWire(env, err, log)
			return
		}
		logPalaceBackupRead(log, env.SchemaVersion, body)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// refusePalaceBackupWire is the one refusal path for all three verbs. A decode
// failure or an unknown action is this boundary's own refusal, classified
// malformed-request; a service refusal keeps the backup leaf's typed code and
// classification, with ERR-PROTOCOL-UNQUALIFIED as the fallback code because an
// untyped error from a validating leaf is a bad request, not a dead transport.
func (r *Router) refusePalaceBackupWire(env Envelope, err error, log *slog.Logger) {
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if !errors.As(err, &typed) && !errors.As(err, &typedPtr) {
		log.Warn("bridge: Palace backup request refused", "schema", env.SchemaVersion,
			"code", string(seam.CodeProtocolUnqualified), "cause_type", string(seam.RefusalMalformedRequest))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	log.Warn("bridge: Palace backup request refused", "schema", env.SchemaVersion,
		"code", string(typedCode(err, seam.CodeProtocolUnqualified)))
	r.replyTypedError(env, err, seam.CodeProtocolUnqualified, err.Error(), log)
}

// logPalaceBackupRead records what an operator needs to tell a listing from a
// verification, and a verified set from one whose digests disagree, without reading
// source. A failed verify is logged at Warn because it is the dangerous outcome —
// the recovery path is broken while appearing to work — and it is still a
// successful reply, not a refusal.
func logPalaceBackupRead(log *slog.Logger, schema string, body any) {
	switch result := body.(type) {
	case seam.PalaceBackupListResult:
		log.Info("bridge: Palace backup list completed", "schema", schema, "sets", len(result.Sets))
	case seam.PalaceBackupVerifyResult:
		args := []any{"schema", schema, "set_id", result.SetID, "databases", len(result.Databases),
			"byte_digest", result.ByteDigest, "structure_digest", result.StructureDigest,
			"ok", result.OK, "cause", result.Cause, "mismatch_keys", len(result.MismatchKeys),
			"verified_at", result.VerifiedAt}
		if result.OK {
			log.Info("bridge: Palace backup verify completed", args...)
			return
		}
		log.Warn("bridge: Palace backup verify reported a mismatch", args...)
	}
}
