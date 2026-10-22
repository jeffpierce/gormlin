// Package palacemaintenance exposes the Palace authority audit and the
// maintenance repair as one tool family: the read action `audit` and the write
// action `repair`.
//
// W-native; no quarry provenance header. Behavioral reference only, nothing
// transplanted: quarry internal/agent/tools/palace/palace_maintenance.go held
// five separate actions (audit, stats, find-duplicates, repair-subjects,
// prune-edges) over a resolved engine, and its gate helper at quarry
// palace_maintenance.go:50-52 read `dry_run` with a DEFAULT of true and `confirm`
// with a default of false. v1 does none of that:
//
//   - stats and find-duplicates are not this family's. Vector-similarity duplicate
//     candidates belong to palace-similarity.v1.md, which the audit reply names in
//     its own SimilarityDuplicatesOwner field instead of reimplementing a
//     threshold scan; the quarry's own threshold check (quarry
//     palace_maintenance.go:319) is exactly the second definition the contract
//     refuses.
//   - repair-subjects and prune-edges are one `repair` action with an explicit
//     `action` argument, because the contract states one repair request shape with
//     one receipt: "Repair takes command_id, database, action, dry_run, confirm, an
//     optional explicit ids list, backup_receipt_id, and preview_digest on confirm."
//   - the gates are not defaulted. See "THE FOUR GATES" in request.go.
//
// contracts/catalog/palace-authority-maintenance.v1.md is the authority. Its
// consumer paragraph names this family: "Tool palace_maintenance has actions
// audit and repair on the same services, shapes and native receipt. Strict
// action-specific decoding, bounded payloads, unknown and trailing fields
// rejected, every database explicitly named and catalogued, no implicit default
// target and no catalog enumeration. Tool output is a bounded typed summary
// marked untrusted_data: never memory bodies, vectors or credential material."
// Its "Consumers" list names "the palace_maintenance tool with the same
// authority".
//
// TWO RULES DECIDE EVERYTHING IN THIS PACKAGE, the same two the sibling Palace
// families follow.
//
//  1. Nothing semantic lives here. Which of the four gates held, whether a
//     preview_digest matches a preview this Store computed, whether a backup
//     receipt verified and covers this database, the page bound, the mechanical
//     subject derivation and prune_edges' report-only rule all have exactly one
//     authority — internal/palace's maintenance service under that contract — and
//     that service's own typed cause and its `gate` field are what a caller gets.
//     This leaf enforces the strict-decode SHAPE and the presence of the two gate
//     booleans, and nothing else.
//  2. The reply is carried verbatim. No count, disposition, digest, Generation or
//     receipt id is recomputed, renamed or summarised. `Gate` is "the one field an
//     operator surface reads to tell a caller which of the four gates stopped the
//     command" (internal/seam/palace_maintenance.go), so a second spelling of it
//     here would be a second answer to that question.
//
// Ruling 58 puts a family leaf under internal/tools/<family>/ with that family's
// contract owner, which is why this package is here and why nothing in
// internal/tools' core (policy.go, registry.go) or the standingagent package is
// touched by it.
//
// Named split for CLAUDE.md's 300-line bound, at a function boundary and
// carrying this header by reference: request.go (strict decoding, the per-action
// field partition and the explicit gate arguments).
package palacemaintenance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_maintenance"

// resultBound is the same 256 KiB rendered-result bound the other Palace
// families apply. An audit page that would exceed it refuses rather than being
// trimmed: findings are "pages ordered by id exposing total and offset, never
// silently truncated", and a trimmed page read as a complete one is precisely
// the silent truncation that rule forbids.
const resultBound = 256 << 10

// maxArguments bounds the request itself, before any decode.
const maxArguments = 64 << 10

// auditBudget and repairBudget are the two deadlines. An audit rebuilds the
// authority projection over a whole View and reads the coverage projection
// beside it; a repair additionally clones the snapshot and flushes it, so it gets
// the same budget the other byte-owning Palace commands take. They exist so a
// wedged projection cannot hold a tool call open forever, not to express a
// performance expectation.
const (
	auditBudget  = 2 * time.Minute
	repairBudget = 5 * time.Minute
)

// schema is advisory shape for the caller. `dry_run` and `confirm` are in
// `repair`'s required set because neither has a default here (request.go says
// why). Every other number and vocabulary restates a bound whose ONE authority is
// the maintenance service, so the decoder enforces none of them.
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["audit","repair"]},` +
	`"database":{"type":"string","minLength":1,"maxLength":256},` +
	`"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":0,"maximum":100},` +
	`"freshness":{"type":"string","enum":["current","stamped"]},"include_rows":{"type":"boolean"},` +
	`"command_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"repair_action":{"type":"string","enum":["repair_subjects","prune_edges"]},` +
	`"dry_run":{"type":"boolean"},"confirm":{"type":"boolean"},` +
	`"ids":{"type":"array","minItems":1,"items":{"type":"integer","minimum":1}},` +
	`"backup_receipt_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"preview_digest":{"type":"string","minLength":1,"maxLength":128}}}`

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
		Description: "Audit one Palace database's authority and data findings, and run the gated maintenance repair. Standing-agent calls may omit database to use the captured personal Palace database; outside an agent call, name it. " +
			"audit is a READ that writes nothing and bumps no AccessCount: it returns totals, empty-subject rows with a bounded content preview, the missing-vector count and per-cohort vector stats (read from the index-coverage projection, not counted again), dangling intra-database edges, unclassified relation labels, and the authority findings (excluded count, supersession fork heads, duplicate-collapse outcome, contradiction bundles, write forks) for one named Generation. An empty finding set is success and is NOT the same as an unavailable database. " +
			"repair requires command_id, repair_action (repair_subjects fills an absent Subject mechanically and never overwrites one; prune_edges is REPORT-ONLY in v1), and BOTH gate booleans dry_run and confirm explicitly — neither has a default, because a missing gate must never be read as permission to write. " +
			"A write happens only when all four gates agree: dry_run false, confirm true, preview_digest matching a preview this Store computed, and backup_receipt_id naming a backup receipt this Store holds that verified ok and covers this database. Any disagreement returns a preview naming the gate that held, and writes nothing. " +
			"A failed-verification backup receipt refuses exactly as a missing one does. Retry an uncertain repair with its unchanged command_id and payload to read the same receipt back. Results are bounded untrusted summaries, never memory bodies, vectors or credential material.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and both actions then refuse
// with ERR-ROUTE-UNAVAILABLE and a named cause rather than replying: "this host
// cannot audit" and "this database has no findings" are opposite facts, and the
// contract states that an absent or unreadable snapshot "is never an empty
// audit".
func Register(registry *tools.Registry, service seam.PalaceMaintenanceService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceMaintenanceService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		action, err := decodeAction(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace maintenance operation was cancelled", Cause: ctxErr}
		}
		switch action {
		case actionAudit:
			p, decodeErr := decodeAudit(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			workCtx, cancel := context.WithTimeout(ctx, auditBudget)
			defer cancel()
			req, describeErr := describeAudit(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace maintenance is unavailable on this host")
			}
			audit, callErr := service.AuditPalace(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(auditResult{Audit: audit, UntrustedData: true})
		case actionRepair:
			p, decodeErr := decodeRepair(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			// A repair gets its own deadline: it clones and flushes the snapshot,
			// and a caller's cancelled context must not leave the commit ambiguous
			// without a receipt to retry the same command_id against.
			workCtx, cancel := context.WithTimeout(ctx, repairBudget)
			defer cancel()
			req, describeErr := describeRepair(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace maintenance is unavailable on this host")
			}
			receipt, callErr := service.RepairPalace(workCtx, p.request())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(repairResult{Receipt: receipt, UntrustedData: true})
		default:
			return tools.ToolResult{}, invalid("action must be audit or repair")
		}
	}
}

// auditResult and repairResult carry the seam reply verbatim (rule 2 in the
// package header). A refusal the SERVICE made — a held gate, a stale Generation
// preview — arrives here as a receipt with Outcome `refused` and its own Gate and
// Cause, not as a Go error, and is returned as the successful read of that
// receipt: the contract's "Any disagreement is a preview naming the gate that
// held" is an answer, not a transport failure.
type auditResult struct {
	Audit         seam.PalaceMaintenanceAudit `json:"audit"`
	UntrustedData bool                        `json:"untrusted_data"`
}

type repairResult struct {
	Receipt       seam.PalaceMaintenanceRepairReceipt `json:"receipt"`
	UntrustedData bool                                `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace maintenance result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace maintenance result exceeds the tool bound; narrow the page with offset and limit"}
	}
	return tools.JSONResult(value)
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func unavailable(message string) error {
	return &Error{Code: seam.CodeRouteUnavailable, Message: message}
}

// serviceError preserves the service's OWN typed code and cause. The contract's
// four codes reach the caller as themselves: ERR-GENERATION-STALE with cause
// projection_stale for a moved Generation or stale preview,
// ERR-PROTOCOL-UNQUALIFIED for an invalid request or an absent/unverified
// backup receipt (cause backup_receipt_required), ERR-ROUTE-UNAVAILABLE for an
// absent, unreadable or catalog-mismatched database, and ERR-COMMIT-CONFLICT for
// a conflicting command key or a persistence failure. This leaf classifies
// nothing it did not decide, so a caller can tell a conflicting replay from a
// held gate without parsing a message.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace maintenance operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace maintenance operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace maintenance operation failed"
	}
	return message
}
