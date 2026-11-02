package bridge

// route_palace_bootstrap.go — the one bridge query
// contracts/catalog/palace-scoped-bootstrap.v1.md names as a consumer: "Bridge
// query gormlin.palace.bootstrap.v1 and the agent tool palace_bootstrap action
// bootstrap call the same service."
//
// W-native; no quarry provenance. Behavioral reference only: the quarry reached
// bootstrap solely through its MCP tool, over an engine resolved from an implicit
// default, with a single-stem routing derivation and an identity fallback. All
// three are the automatic selection r52 forbids and the contract records as
// dropped; nothing is carried from it.
//
// FOUR RULES DECIDE THE SHAPE OF THIS FILE.
//
//   - IT IS A QUERY AND NEVER A COMMAND. "PalaceBootstrapService.Bootstrap is a
//     query, not a command: no command_id, no CAS fence, no durable receipt, because
//     it writes nothing." So the schema is registered for KindQuery and KindReply and
//     deliberately NOT for KindCommand: a command-shaped bootstrap is refused by the
//     allowlist before any route sees it. Bootstrap "never writes, never bumps
//     AccessCount or LastAccessed, and never persists its answer as a claim", so
//     there is nothing for a command lane to fence.
//   - THE UNKNOWN-ROLE REFUSAL IS THIS DECODE. "An unknown scope role key refuses
//     rather than being ignored, so one typo cannot read the wrong database forever
//     while every response looks healthy." encoding/json's DisallowUnknownFields
//     walks the nested `scope` object too, so `{"scope":{"personl":"x"}}` is refused
//     here by name instead of arriving as an empty scope that composes with nothing.
//     internal/palace/bootstrap_scope.go's header records this division explicitly:
//     the quarry refused unknown keys by walking a raw map, and W refuses them by
//     strict decoding at the wire boundary, which is this file and the tool leaf.
//   - EVERY OTHER RULE IS THE SERVICE'S, INCLUDING THE ONE THAT MATTERS MOST. The
//     refusal for naming neither profile nor scope is stated once, by the stage that
//     would otherwise do the deriving, because it is the contract's spine: "A call
//     naming neither profile nor scope refuses and says so; it never derives a
//     routing, never reads the caller's identity database, and never substitutes a
//     default." So are the unknown-profile refusal listing the configured profiles,
//     the `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` name discipline, the six role names, the
//     four 0..25 limits and the 128-stub total. This edge validates the request bound,
//     unknown fields and trailing JSON, and nothing else.
//   - A NIL SERVICE REFUSES AND NEVER ANSWERS AN EMPTY ORIENTATION. "Absence is
//     reported as absence: bootstrap never concludes 'first session', 'no project
//     memory' or 'nothing waiting' from a source it failed to read." An unwired host
//     is the same shape of mistake one level further out, so it is classified
//     capability-not-wired rather than served as an orientation with every arm empty
//     — which a surface would render as a fresh, memoryless session.
//
// cause_type (contracts/catalog/wire-contract.v1.md, "Refusal cause vocabulary"):
// this boundary classifies the refusals IT owns — a malformed payload is
// malformed-request, an unwired capability is capability-not-wired — and for a
// service refusal it uses replyTypedError, which prefers the producer's own
// classification. Nothing here invents a cause from the service's free-text
// underlying_cause.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaPalaceBootstrap is the contract's one bridge query. There is one action
// and one service method, so the schema carries no action discriminator of its
// own.
const SchemaPalaceBootstrap = "gormlin.palace.bootstrap.v1"

func init() {
	schemaTable[KindQuery][SchemaPalaceBootstrap] = struct{}{}
	schemaTable[KindReply][SchemaPalaceBootstrap] = struct{}{}
}

// bootstrapRequestBound is the shape bound for the payload: a profile name, six
// database names and four integers. 8 KiB is generous for that and small enough
// that a blob is refused before it is parsed.
const bootstrapRequestBound = 8 << 10

// palaceBootstrapBudget is one orientation's deadline. The call acquires up to six
// Views one at a time, reads a bounded arm from each and releases every one before
// returning, so it is short work; the budget bounds the lane slot so a wedged
// snapshot load cannot hold a diagnostic slot indefinitely.
const palaceBootstrapBudget = 1 * time.Minute

// decodePalaceBootstrapWire is strict decoding at the boundary: request bound
// first, then unknown fields (including inside `scope`), then trailing JSON.
func decodePalaceBootstrapWire(raw []byte, target any) error {
	if len(raw) > bootstrapRequestBound {
		return errors.New("Palace bootstrap request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace bootstrap request fields are invalid; scope names the six roles personal, shared, about, project, sessions and handoff.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace bootstrap request contains trailing JSON.")
	}
	return nil
}

// routePalaceBootstrap serves the one query.
func (r *Router) routePalaceBootstrap(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceBootstrap == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank orientation is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, palaceBootstrapBudget)
		defer cancel()
		var request seam.PalaceBootstrapRequest
		if err := decodePalaceBootstrapWire(env.Payload, &request); err != nil {
			r.refusePalaceBootstrapWire(env, err, log)
			return
		}
		route, err := palacescope.ResolveWorkspaceBootstrap(ctx, deps.PalaceBootstrapWorkspaceRoot,
			deps.PalaceBootstrap, request, "")
		if err != nil {
			r.refusePalaceBootstrapWire(env, err, log)
			return
		}
		request = route.Request
		if !palacescope.BootstrapRequestHasRoute(request) {
			response := seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false})
			logPalaceBootstrapRead(log, env.SchemaVersion, response)
			kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, response)
			r.post(kind, payload, env.CorrelationID)
			return
		}
		response, err := deps.PalaceBootstrap.Bootstrap(ctx, request)
		if err != nil {
			r.refusePalaceBootstrapWire(env, err, log)
			return
		}
		response = seam.WithMissingPalaceBootstrapRoles(response)
		logPalaceBootstrapRead(log, env.SchemaVersion, response)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, response)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// refusePalaceBootstrapWire is the one refusal path. A decode failure is this
// boundary's own refusal and is classified malformed-request; a service refusal
// keeps the service's typed code and whatever classification it set, with
// ERR-PROTOCOL-UNQUALIFIED as the fallback code because an untyped error from a
// validating stage is a bad request, not a dead transport.
func (r *Router) refusePalaceBootstrapWire(env Envelope, err error, log *slog.Logger) {
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if !errors.As(err, &typed) && !errors.As(err, &typedPtr) {
		log.Warn("bridge: Palace bootstrap request refused", "schema", env.SchemaVersion,
			"code", string(seam.CodeProtocolUnqualified), "cause_type", string(seam.RefusalMalformedRequest))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	log.Warn("bridge: Palace bootstrap request refused", "schema", env.SchemaVersion,
		"code", string(typedCode(err, seam.CodeProtocolUnqualified)))
	r.replyTypedError(env, err, seam.CodeProtocolUnqualified, err.Error(), log)
}

// logPalaceBootstrapRead records what an operator needs in order to tell a
// complete orientation from one with a role missing, and to know which Generation
// each arm was read at, without reading source. complete and the per-role
// availability are logged because "a named role whose database is absent ... is
// marked incomplete" and "neither is ever presented as an empty arm": an arm count
// of 0 beside available=true is a real empty database, and the same 0 beside
// available=false is a read that did not happen. Subjects, content, handoff bodies
// and credential material never appear; the handoff is logged only as its byte
// counts, and memory ids are operation-scoped fields rather than metric labels.
func logPalaceBootstrapRead(log *slog.Logger, schema string, response seam.PalaceBootstrapResponse) {
	args := []any{"schema", schema, "profile", response.Profile,
		"profile_revision", response.ProfileRevision, "complete", response.Complete,
		"recent_count", len(response.Recent), "sessions_count", len(response.Sessions),
		"project_count", len(response.Project), "shared_count", len(response.Shared),
		"about_count", len(response.About), "roles", len(response.Roles)}
	if response.Handoff != nil {
		args = append(args, "handoff_returned_bytes", response.Handoff.Range.ReturnedBytes,
			"handoff_total_bytes", response.Handoff.Range.TotalBytes,
			"handoff_partial", response.Handoff.Range.Partial)
	}
	for _, role := range response.Roles {
		args = append(args, "role_"+role.Role+"_database", role.Database,
			"role_"+role.Role+"_available", role.Available)
		if role.Provenance != nil {
			args = append(args, "role_"+role.Role+"_sequence", role.Provenance.Sequence)
		}
	}
	// An incomplete orientation is logged at Warn: it is the outcome a surface can
	// most easily render as a healthy empty session, which is the conclusion the
	// contract forbids, so it must be visible in a log an operator skims.
	if !response.Complete {
		log.Warn("bridge: Palace bootstrap returned an incomplete orientation", args...)
		return
	}
	log.Info("bridge: Palace bootstrap completed", args...)
}
