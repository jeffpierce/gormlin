// ported from the earlier implementation's MCP server.
// ported 2026-09-21
// seam adaptation: the earlier permissions.PermissionManager gate and its
// tools.WithAgentName identity stamp are replaced by Gormlin's tools.Policy seam and
// tools.Origin{Kind: seam.FaceOriginKind, ID: face label}; dispatch is
// *tools.Registry.Run over the raw json.RawMessage arguments rather than
// Tool.Execute over a decoded map, so the decoded map is used only to validate
// the argument shape and to read the family's `action` for the policy decision
// and the log record.
// divergences: the identity is per face and never caller-supplied, and the
// Policy that admits a face is tools.AllowToolFace (the tools owner's), never a
// widening of AllowAllLocal. Dropped earlier symbols, each named rather than
// silently absent: the 2026-08-06 unconditional permissions.WithTrusted stamp
// (Gormlin has no trust context and the Policy decides per face), VisibleBrowser /
// tools.WithInteractiveChat and browserFileModeValue (no browser family is
// exposed through a face in v1 — the manifest's own "not carried" row for
// browser_file_mode.go), and the landed-origin TOCTOU recheck
// (requestUsesLandedOrigin / requestUsesOriginScopedSubject, from the
// not-carried origin-scoping files).
package toolface

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// callSequence numbers this process's face dispatches for the log only
// ("call_seq"). It restarts at 1 with the process, so it is NOT an identity:
// the operation id on every record, on the tools.ToolCall and on the writer
// stamp is a process-independent seam.NewOpaqueID. It is an operation-scoped
// field, never a metric label.
var callSequence atomic.Int64

const codeToolTierUnavailable = "ERR-TOOL-TIER-UNAVAILABLE"

// callOutcome is one tools/call's outcome before any wire encoding.
type callOutcome struct {
	// family is the served tool's registered name: the name result mapping
	// uses for its resource URIs and spill files. Empty when the call ended
	// before its name was resolved.
	family   string
	result   tools.ToolResult
	protoErr *jsonrpc.Error
}

// runCall runs one tools/call through every step this face applies, with no
// protocol envelope in it, so any transport can serve it.
//
// Error taxonomy, carried from the earlier implementation: an unknown tool or
// arguments that are not a JSON object is a PROTOCOL error (protoErr, invalid
// params, naming the face); a tool that runs and fails, and every refusal
// (application closing, permission mode unavailable, policy, role, tier,
// operator permission, database access), is an EXECUTION error: an IsError
// result carrying the owner's own instructive message and code, so the caller
// can correct its next call. A refusal NAMES WHICH FACE refused, because the
// remedy is edited per face.
func (s *Server) runCall(ctx context.Context, name string, args json.RawMessage) (family string, result tools.ToolResult, protoErr *jsonrpc.Error) {
	owned, release, refused := s.beginFaceCall(ctx)
	if refused != nil {
		return refused.family, refused.result, refused.protoErr
	}
	defer release()
	outcome := s.dispatchCall(owned, name, args)
	return outcome.family, outcome.result, outcome.protoErr
}

// beginFaceCall registers the call with the application-close tracker, so a
// reversible close cancels it and waits for it. While the application is
// closing the call is refused before anything else is read.
func (s *Server) beginFaceCall(ctx context.Context) (context.Context, func(), *callOutcome) {
	if s.opts.Permissions == nil {
		return ctx, func() {}, nil
	}
	owned, release, err := s.opts.Permissions.beginCall(ctx)
	if err != nil {
		s.log().Info("tools/call refused before dispatch", "receipt", true,
			"decision", "denied", "cause", err.Error())
		refused := s.faceRefusal("", err.Error())
		return ctx, func() {}, &refused
	}
	return owned, release, nil
}

// dispatchCall is every step after the close tracker, in order: served name,
// argument shape, records, permission mode, face policy, face origin, role,
// execution context (with the Ask-card conversation), access gate and writer
// stamp, guarded registry dispatch, gate-asked detection, outcome record.
//
// The served families are pinned once, here: the name, the policy, the role's
// admitted set and the dispatch all use the registry the call started with, so
// a families edit during the call neither splits it nor ends it.
func (s *Server) dispatchCall(ctx context.Context, name string, args json.RawMessage) callOutcome {
	pinned := s.familiesNow()
	definition, served := pinned.definition(name)
	if !served {
		// A family this face does not expose is not listed and not callable.
		// It is reported as an unknown tool, because from this face's caller's
		// point of view it does not exist here.
		s.log().Info("tools/call refused: no such tool on this face", "receipt", true,
			"decision", "denied", "tool", name)
		return callOutcome{protoErr: invalidParams(fmt.Sprintf(
			"unknown tool %q on tool face %q — call tools/list for the set this face serves",
			name, s.opts.Label))}
	}
	family := definition.Name

	arguments := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &arguments); err != nil {
			s.log().Info("tools/call refused: arguments are not a JSON object", "receipt", true,
				"decision", "denied", "family", family, "cause", err.Error())
			return callOutcome{family: family, protoErr: invalidParams(fmt.Sprintf(
				"arguments for %q must be a JSON object: %v", name, err))}
		}
	}
	action, recorded := callActions(family, arguments)

	operationID := string(seam.NewOpaqueID())
	log := s.log().With(seam.LogKeyOperationID, operationID, "call_seq", callSequence.Add(1),
		"face_id", s.opts.FaceID, "family", family, "action", recorded)
	permissionTier, refused := s.resolvePermissionTier(ctx, log, family, action)
	if refused != nil {
		return *refused
	}

	origin := s.Origin()
	// A missing face policy remains a transport wiring refusal. Configured face
	// policies are compatibility allow adapters; the Registry tier gate still
	// runs before the family's per-database PalaceGate.
	decision := pinned.policy.Decide(ctx, origin, family, action, tools.Resource{})
	if !decision.Allow {
		log.Info("tools/call refused by policy", "receipt", true,
			"decision", "denied", "code", decision.Code, "cause", decision.Reason)
		return s.faceRefusal(family, fmt.Sprintf(
			"%s: tool face %q refused %q: %s. Edit this face's palace.tool_face families to change it.",
			decision.Code, s.opts.Label, name, decision.Reason))
	}

	// The face's own identity, exactly. WithOrigin, not WithOriginFallback: a
	// face never inherits another provenance and never borrows the local GUI's.
	ctx = tools.WithOrigin(ctx, origin)
	// The role is re-read for every call, so an edit to the role applies to the
	// next call. Registry.Run enforces the admitted set per family and action.
	admitted, roleErr := s.admitted(ctx, pinned.registry)
	if roleErr != nil {
		s.logRoleUnavailable(methodToolsCall, roleErr)
		return s.faceRefusal(family, fmt.Sprintf(
			"%s: tool face %q could not resolve the tools its role %q grants, so %s %s was not run: %v",
			tools.CodeToolRoleDenied, s.opts.Label, s.opts.Role, family, action, roleErr))
	}
	execution := tools.ExecutionContext{
		OperationID: seam.OpaqueID(operationID), ToolCallID: operationID,
		ConfigRevision: permissionTier.ConfigRevision, PermissionTier: permissionTier,
		Admitted: admitted,
	}
	if s.opts.Permissions != nil {
		execution = s.opts.Permissions.operatorConversation(ctx, log, s.opts.Role, execution)
	}
	ctx = tools.WithExecutionContext(ctx, execution)

	// The gate and the writer stamp enter the context HERE and nowhere else, so
	// nothing a caller sends can supply or replace either. The gate pins the
	// face's active access snapshot for this one call. The stamp carries the face
	// principal, the role the face serves (the role guard lets a face serving
	// Prime make Prime-only changes) and this call's opaque operation id; Model and Route stay empty
	// because the face cannot know the caller's model (contract section 1).
	gate := s.newCallGate(operationID, log)
	ctx = seam.WithPalaceGate(ctx, gate)
	stamp := seam.WriterStamp{Kind: seam.WriterKindToolFace, FaceRole: s.opts.Role, OperationID: operationID}
	if s.opts.FaceID != "" {
		stamp.Principal = seam.FacePrincipal(s.opts.FaceID)
	}
	ctx = seam.WithWriter(ctx, stamp)

	start := time.Now()
	result, execErr := s.executeSafely(ctx, log, pinned.registry, family, args, operationID)
	duration := time.Since(start)
	tierDenied := execErr == nil && result.IsError && strings.HasPrefix(result.Content, tools.CodeToolTierDenied+":")
	if !tierDenied {
		s.checkGateAsked(log, family, action, gate, execErr != nil || result.IsError)
	}
	if execErr != nil {
		log.Warn("tools/call failed", "effect", "error_returned_to_caller", "decision", "allowed", "outcome", "error",
			"duration_ms", duration.Milliseconds(), "cause", execErr.Error())
		return s.faceRefusal(family, execErr.Error())
	}
	log.Debug("tools/call served", "decision", "allowed",
		"outcome", outcomeWord(result.IsError), "duration_ms", duration.Milliseconds(),
		"result_bytes", len(result.Content), "blocks", mappedBlockCount(result))
	return callOutcome{family: family, result: result}
}
