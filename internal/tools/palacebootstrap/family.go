// Package palacebootstrap exposes scoped Palace bootstrap as one tool family
// with one action, `bootstrap`: the single explicit call that orients a session
// over databases the caller names.
//
// Gormlin-native; nothing ported. Behavioral reference only, nothing
// transplanted: the earlier implementation's palace_bootstrap tool
// generated its tool schema from its own role table
// (scopeRoleDoc/scopeSchemaProperties), derived a
// routing from a single database stem and carried a mailbox peek. The stem
// derivation remains excluded; an omitted profile/scope may route only the
// elected agent's explicitly configured personal role. Mailboxes are out of scope here; the wire shape is
// internal/seam/palace_bootstrap.go's.
//
// The scoped-bootstrap contract is the authority: "Bridge
// query gormlin.palace.bootstrap.v1 and the agent tool palace_bootstrap action
// bootstrap call the same service. Strict JSON decoding, bounded payloads,
// unknown and trailing fields refused." Its Consumer sentence names "the agent
// tool palace_bootstrap, the bridge query gormlin.palace.bootstrap.v1, the Admin
// Memory Bank orientation panel, and the loopback HTTP/MCP face".
//
// THREE RULES DECIDE EVERYTHING IN THIS PACKAGE.
//
//  1. Nothing routing-specific lives here. The host's captured workspace
//     `.palace.toon` profile/scope, caller's explicit profile/scope, and their
//     precedence are resolved by internal/palacecontext; the native bootstrap
//     service resolves profile roles and rejects unknown profiles. The
//     `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` name
//     discipline, the six role names, the four 0..25 limits and their defaults,
//     the 128-stub total and the 65536-byte handoff bound all have exactly one
//     authority — internal/palace's BootstrapService under that contract — and
//     that service's own typed cause is what a caller gets. This leaf enforces
//     the strict-decode SHAPE and nothing else.
//  2. Missing configuration stays visible. With no workspace route or explicit
//     personal identity mapping, the host returns six missing role statuses and
//     reads nothing; it never derives workspace databases from an identity stem.
//  3. The response is carried verbatim. No arm is reordered, no stub is
//     summarised, no role status is collapsed, the echoed scope is not
//     recomputed, `complete` is not inferred from whether an arm is empty, and no
//     per-role Generation is renamed. An omitted arm with a named notice and
//     complete=false is the contract's way of saying "absence is reported as
//     absence"; flattening any of that into an empty list would make this leaf
//     assert a state nobody observed.
//
// A family leaf lives under internal/tools/<family>/ with that family's
// contract owner, which is why this package is here and why nothing in
// internal/tools' core (policy.go, registry.go) or the standingagent package is
// touched by it.
//
// Named split for the 300-line file limit, at a function boundary and
// carrying this header by reference: request.go (strict decoding).
package palacebootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_bootstrap"

// resultBound is this family's rendered-result bound, and it is deliberately
// larger than the 256 KiB the sibling Palace families use, for one reason: the
// contract's own maximum legitimate answer is bigger. A bootstrap response may
// carry a 65536-byte handoff body (the memory operator's max_bytes, reused here)
// plus up to 128 stubs, and JSON string escaping can expand that body several
// times over. A bound below the contract's own maximum would refuse a request the
// contract permits, which is worse than a large answer: the operator would read
// "too large" for the orientation the contract says they may ask for. Anything
// past this is not a bootstrap answer.
const resultBound = seam.PalaceBootstrapMaxReplyBytes

// maxArguments bounds the request itself, before any decode. The whole request is
// a profile name, six database names and four integers.
const maxArguments = 8 << 10

// callBudget is one bootstrap call's deadline. The call acquires up to six Views
// one at a time, reads a bounded arm from each and releases them, so it is short
// work; the budget exists so a wedged snapshot load cannot hold a tool call open
// forever, not to express a performance expectation.
const callBudget = 1 * time.Minute

// schema is advisory shape for the caller. Every number and name in it restates a
// rule whose ONE authority is the bootstrap service (see rule 1 in the package
// header), so the decoder enforces none of them and a value that slips past the
// schema is refused by the service with the service's own cause. Neither `profile`
// nor `scope` is marked required, because "exactly one of them, or both" is not
// expressible in this schema dialect and the refusal for naming neither is the
// service's own (rule 2).
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["bootstrap"]},` +
	`"profile":{"type":"string","minLength":1,"maxLength":128},` +
	`"scope":{"type":"object","additionalProperties":false,"properties":` +
	`{"personal":{"type":"string"},"shared":{"type":"string"},"about":{"type":"string"},` +
	`"project":{"type":"string"},"sessions":{"type":"string"},"handoff":{"type":"string"}}},` +
	`"session_limit":{"type":"integer","minimum":0,"maximum":25},` +
	`"project_limit":{"type":"integer","minimum":0,"maximum":25},` +
	`"recent_limit":{"type":"integer","minimum":0,"maximum":25},` +
	`"context_limit":{"type":"integer","minimum":0,"maximum":25}}}`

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
		Description: "Orient a session over Palace databases. The host applies its captured workspace .palace.toon profile and role scopes; an explicit caller profile can select the baseline and an explicit scope overrides only its named roles. " +
			"The six roles are personal, shared, about, project, sessions and handoff, and every one is a WHOLE catalogued database name — nothing concatenates a stem, no name is derived from another. Without workspace routing, a no-argument standing-agent call reads its explicitly configured personal role and, where this Gormlin's setup routed it, the about role (notes about the person you work with); all other unconfigured roles are returned as missing. " +
			"An unknown profile name is refused with the configured profiles listed, never a fallback to another routing, and an unknown role key is refused rather than ignored so one typo cannot read the wrong database forever while every response looks healthy. " +
			"The latest handoff comes back as CONTENT, because it is written to be read whole, with the memory operator's own content range (offset_bytes, max_bytes up to 65536, total_bytes, returned_bytes, next_offset, complete, eof, sha256); a partial body is marked partial and further pages are chased through palace_memory get, not through a second bootstrap. Every other entry is a stub of id, subject and one timestamp. " +
			"session_limit, project_limit, recent_limit and context_limit are each 0..25 (defaults 3, 6, 6, 3); an explicit 0 is a valid request for no entries from that arm, and asking for more than 25 refuses rather than truncating silently. " +
			"THERE IS NO SEARCH HERE. Bootstrap has no recall arm and no query: recall is a separate palace_recall call with its own text, its own generations and its own gate reason. There is no mailbox arm in v1. " +
			"Every resolved role is echoed back as the denominator of what was read, each arm carries the generation (database, digest, sequence) it was read at, and roles are read at SEPARATE INSTANTS — a bootstrap answer is not a cross-database snapshot. A named role whose database is absent or unreadable is reported as an omitted arm with a per-role notice and complete=false, NEVER as an empty arm: this tool never concludes 'first session', 'no project memory' or 'nothing waiting' from a source it failed to read. " +
			"It writes nothing: no memory, no edge, no receipt, no access counter, no LastAccessed bump. Output is bounded data carrying its exact database and generation provenance.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and the action then refuses
// with ERR-ROUTE-UNAVAILABLE and a named cause rather than returning an empty
// orientation: "this host cannot read the Palace" and "this scope has no memory
// in it" are opposite facts, and an empty orientation read as the second is
// exactly the "first session" conclusion the contract forbids.
func Register(registry *tools.Registry, service seam.PalaceBootstrapService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceBootstrapService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		request, err := decodeBootstrap(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace bootstrap operation was cancelled", Cause: ctxErr}
		}
		workCtx, cancel := context.WithTimeout(ctx, callBudget)
		defer cancel()
		execution := tools.ExecutionContextFrom(ctx)
		route, routeErr := palacescope.ResolveWorkspaceBootstrapUnresolved(execution.WorkspaceRoot,
			request.request(), execution.ExplicitPersonalPalaceDatabase)
		if routeErr != nil {
			slog.WarnContext(ctx, "Palace bootstrap workspace routing failed", "module", "palace", "operation_id", execution.OperationID,
				"tool_call_id", call.ID, "effect", "bootstrap_not_run", "cause", serviceError(routeErr).Error())
			return tools.ToolResult{}, serviceError(routeErr)
		}
		request.PalaceBootstrapRequest = route.Request
		if service == nil {
			return tools.ToolResult{}, unavailable("Palace bootstrap is unavailable on this host")
		}
		if !palacescope.BootstrapRequestHasRoute(request.request()) {
			missing := seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false})
			return boundedJSON(bootstrapResult{Bootstrap: missing})
		}
		// Authorize on the resolved role databases (read on all six) before any
		// is read; the service then runs the pinned routing that was authorized.
		executed, prepared, accessErr := authorizeBootstrap(workCtx, service, request, execution.ExplicitPersonalPalaceDatabase)
		if accessErr != nil {
			return tools.ToolResult{}, accessErr
		}
		if service == nil {
			return tools.ToolResult{}, unavailable("Palace bootstrap is unavailable on this host")
		}
		var response seam.PalaceBootstrapResponse
		var callErr error
		if prepared != nil {
			response, callErr = prepared(workCtx)
		} else {
			response, callErr = service.Bootstrap(workCtx, executed)
		}
		if callErr != nil {
			return tools.ToolResult{}, serviceError(callErr)
		}
		return boundedJSON(bootstrapResult{Bootstrap: seam.WithMissingPalaceBootstrapRoles(response)})
	}
}

// bootstrapResult carries the seam response verbatim (rule 3 in the package
// header). complete, the echoed scope, the per-role statuses and every arm are
// the service's own values; nothing here recomputes one from another.
type bootstrapResult struct {
	Bootstrap seam.PalaceBootstrapResponse `json:"bootstrap"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace bootstrap result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace bootstrap result exceeds the tool bound; lower the per-arm limits or read the handoff through palace_memory get"}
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
// two codes reach the caller as themselves: ERR-PROTOCOL-UNQUALIFIED for no
// routing, an unknown profile, an unknown role, an invalid database name or an
// out-of-range limit, and ERR-ROUTE-UNAVAILABLE with cause
// projection_unavailable for a role that failed to load. There is no
// ERR-GENERATION-STALE path, because every arm is a stamped read of the
// Generation it acquired and there is no delegated recall arm to refuse.
// A cancelled context is reported as cancelled, not as a route failure, and
// carries no partial orientation with it.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace bootstrap operation was cancelled", Cause: err}
	}
	var workspace *palacescope.WorkspaceError
	if errors.As(err, &workspace) {
		return &Error{Code: seam.CodeRouteUnavailable, Message: workspace.Message, Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace bootstrap operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace bootstrap operation failed"
	}
	return message
}
