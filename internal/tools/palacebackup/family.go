// Package palacebackup exposes Palace backup, restore, rehearsal, listing and
// verification as one tool family: the three write actions `backup`, `restore`
// and `rehearse` and the two read actions `list` and `verify`.
//
// W-native; no quarry provenance header, and this family has no behavioral
// reference to carry: the quarry has no backup tool, no receipt, no command
// identity and no idempotent replay for backup at all
// (internal/seam/palace_backup.go says so at the service). Its
// dbmanager_backup.go / backup_restore.go / migration_rehearsal.go are the
// behavioral reference for the Store's copier, not for this surface.
//
// contracts/catalog/palace-backup.v1.md is the authority. Its "Identity and wire
// shape" paragraph names this family: "Commands: gormlin.palace.backup.mutate.v1
// with actions `backup`, `restore`, `rehearse`. Queries:
// gormlin.palace.backup.list.v1 and gormlin.palace.backup.verify.v1. Agent tool
// `palace_backup` has the same five actions and the same shapes. Strict
// action-specific JSON decoding; unknown or trailing fields and fields belonging
// to another action are rejected, not ignored. Tool output is bounded receipt data
// marked `untrusted_data` with exact database and command provenance, and never
// carries memory content." Its "Consumers" paragraph lists this tool by name.
//
// THREE RULES DECIDE EVERYTHING IN THIS PACKAGE.
//
//  1. Nothing semantic lives here. The 1..64 database count, the catalogued-name
//     rule, the absolute/outside-the-store-root/empty target directory, the
//     512 MiB artifact bound, the 3-attempt re-acquire, the set-id shape, the
//     replay rule and the two digests all have exactly one authority —
//     internal/palace's backup leaf under that contract — and that leaf's own
//     typed cause is what a caller gets. This leaf enforces the strict-decode
//     SHAPE and the presence of command_id on the three commands, and nothing
//     else.
//  2. The receipt is carried verbatim. No digest, count, mismatch key, set id or
//     `replayed` flag is recomputed, renamed or summarised. `verify_ok` is the
//     field palace-authority-maintenance.v1.md's repair gate reads (contradiction
//     8), so a second spelling of it here would be a second answer to "is this
//     backup trustworthy".
//  3. A FAILED VERIFICATION IS A SUCCESSFUL READ OF A BAD RECEIPT, NOT AN ERROR.
//     The contract's two bad outcomes are "the backup failed" and "the backup was
//     taken and is not trustworthy", and it says the second "is the more
//     dangerous, because it means the recovery path is broken while appearing to
//     work". A verify whose digests disagree therefore returns its result with
//     `ok` false, its cause and its mismatch keys — a Go error would collapse the
//     two outcomes into one and hide which happened.
//
// Ruling 58 puts a family leaf under internal/tools/<family>/ with that family's
// contract owner, which is why this package is here and why nothing in
// internal/tools' core (policy.go, registry.go) or the standingagent package is
// touched by it.
//
// Named split for CLAUDE.md's 300-line bound, at a function boundary and carrying
// this header by reference: request.go (strict decoding and the per-action field
// partition).
package palacebackup

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_backup"

// resultBound is the same 256 KiB rendered-result bound the other Palace families
// apply. A listing that would exceed it refuses rather than being trimmed: a
// trimmed set list read as the complete one would let an operator conclude a set
// does not exist.
const resultBound = 256 << 10

// maxArguments bounds the request itself, before any decode.
const maxArguments = 64 << 10

// The three deadlines. A backup copies up to 512 MiB per artifact and then
// verifies by reload; a restore or rehearsal additionally installs and re-decodes
// every artifact, and a rehearsal does that twice; a list or verify reads the
// ledger and (for verify) decodes one set. They exist so a wedged copy cannot hold
// a tool call open forever, not to express a performance expectation.
const (
	mutateBudget   = 15 * time.Minute
	rehearseBudget = 30 * time.Minute
	queryBudget    = 5 * time.Minute
)

// schema is advisory shape for the caller. Every number and rule in it restates a
// bound whose ONE authority is the backup leaf (see rule 1 in the package
// header), so the decoder enforces none of them.
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["backup","restore","rehearse","list","verify"]},` +
	`"command_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"databases":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string","minLength":1,"maxLength":256}},` +
	`"expected_generation":{"type":"object","additionalProperties":{"type":"string"}},` +
	`"set_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"target_dir":{"type":"string","minLength":1,"maxLength":4096},` +
	`"database":{"type":"string","minLength":1,"maxLength":256}}}`

type Error struct {
	Code    seam.Code
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: FamilyName,
		Description: "Back up, verify, restore and rehearse Palace databases. Every request names its databases or its set explicitly; nothing enumerates the catalog, so a whole-store backup is an operator naming every database. " +
			"backup takes command_id and databases (1..64, each already catalogued) and optionally expected_generation per database: it copies each database's exact durable bytes plus the catalog file into ONE set with ONE receipt, verifies every artifact by reload, and records the byte digest and the structure digest. " +
			"rehearse takes command_id, databases and an absolute target_dir outside the store root: it backs the named databases up and reconstructs that set TWICE, proving the structure digest is stable across two independent reconstructions. " +
			"restore takes command_id, set_id and an absolute target_dir outside the store root that is empty or nonexistent. RESTORE IS REHEARSAL-ONLY in v1: it reconstructs a verified set into that directory and NEVER writes over a live database's bytes. A restore target database must already be catalogued; there is no flag that creates one. " +
			"list takes an optional database and reports each recorded set's id, databases, artifacts, digests and last verify outcome — it NEVER implies a fresh verification. verify takes set_id and re-runs the decode and digest comparison against that set, writing nothing to either path; its result is an observation at read time, not a standing guarantee. " +
			"A verify that FAILS is a successful read of a bad receipt: ok is false with a cause and mismatch keys, because a backup taken and not trustworthy is more dangerous than one that failed outright. " +
			"A verified backup receipt is what the palace_maintenance repair gate names, so record the command_id. Retry an uncertain command with its unchanged command_id and payload to read the same receipt back with replayed true and no second copy. v1 never deletes or prunes a set. Results are bounded untrusted receipt summaries: database names, counts, digests and paths only, never memory content or vectors.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and every action then refuses
// with ERR-ROUTE-UNAVAILABLE rather than replying: "this host cannot back up" and
// "this host has no backup sets" are opposite facts, and an operator reading an
// empty list as the second when it is the first would believe a recovery path
// exists that does not.
func Register(registry *tools.Registry, service seam.PalaceBackupService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceBackupService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		action, err := decodeAction(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace backup operation was cancelled", Cause: ctxErr}
		}
		switch action {
		case actionBackup, actionRestore, actionRehearse:
			return runMutation(ctx, service, action, call.Arguments)
		case actionList:
			p, decodeErr := decodeList(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			workCtx, cancel := context.WithTimeout(ctx, queryBudget)
			defer cancel()
			req, describeErr := describeList(workCtx, service, p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace backup is unavailable on this host")
			}
			result, callErr := service.ListBackups(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(listResult{List: result, UntrustedData: true})
		case actionVerify:
			p, decodeErr := decodeVerify(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			workCtx, cancel := context.WithTimeout(ctx, queryBudget)
			defer cancel()
			req, describeErr := describeVerify(workCtx, service, p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace backup is unavailable on this host")
			}
			// Rule 3: a mismatched digest arrives here as a result with ok=false,
			// not as an error, so the two bad outcomes stay distinguishable.
			result, callErr := service.VerifyBackup(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(verifyResult{Verify: result, UntrustedData: true})
		default:
			return tools.ToolResult{}, invalid("action must be backup, restore, rehearse, list or verify")
		}
	}
}

// runMutation serves the three actions of the one command envelope. They share a
// decoder and a result shape because the contract gives them one:
// "Backup, Restore and Rehearse share one command envelope
// (gormlin.palace.backup.mutate.v1) distinguished by Action; each action accepts
// only its own fields, and a field that belongs to another action is refused
// rather than ignored" (internal/seam/palace_backup.go). A rehearsal gets the
// longer budget because it reconstructs the set twice.
func runMutation(ctx context.Context, service seam.PalaceBackupService, action string, raw []byte) (tools.ToolResult, error) {
	p, err := decodeMutation(raw, action)
	if err != nil {
		return tools.ToolResult{}, err
	}
	budget := mutateBudget
	if action == actionRehearse {
		budget = rehearseBudget
	}
	workCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	req, describeErr := describeMutation(workCtx, service, p)
	if err := authorize(workCtx, req, describeErr); err != nil {
		return tools.ToolResult{}, err
	}
	if service == nil {
		return tools.ToolResult{}, unavailable("Palace backup is unavailable on this host")
	}
	var receipt seam.PalaceBackupReceipt
	var callErr error
	switch action {
	case actionBackup:
		receipt, callErr = service.Backup(workCtx, p.request())
	case actionRestore:
		receipt, callErr = service.Restore(workCtx, p.request())
	default:
		receipt, callErr = service.Rehearse(workCtx, p.request())
	}
	if callErr != nil {
		return tools.ToolResult{}, serviceError(callErr)
	}
	return boundedJSON(receiptResult{Receipt: receipt, UntrustedData: true})
}

// The four result shapes carry the seam reply verbatim (rule 2 in the package
// header).
type receiptResult struct {
	Receipt       seam.PalaceBackupReceipt `json:"receipt"`
	UntrustedData bool                     `json:"untrusted_data"`
}

type listResult struct {
	List          seam.PalaceBackupListResult `json:"list"`
	UntrustedData bool                        `json:"untrusted_data"`
}

type verifyResult struct {
	Verify        seam.PalaceBackupVerifyResult `json:"verify"`
	UntrustedData bool                          `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace backup result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace backup result exceeds the tool bound; narrow a listing with database"}
	}
	return tools.JSONResult(value)
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func unavailable(message string) error {
	return &Error{Code: seam.CodeRouteUnavailable, Message: message}
}
