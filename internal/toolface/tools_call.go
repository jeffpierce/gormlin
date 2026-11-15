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
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ToolsCallParams is the tools/call request's params member.
type ToolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// callSequence numbers this process's face dispatches for the log only
// ("call_seq"). It restarts at 1 with the process, so it is NOT an identity:
// the operation id on every record, on the tools.ToolCall and on the writer
// stamp is a process-independent seam.NewOpaqueID. It is an operation-scoped
// field, never a metric label.
var callSequence atomic.Int64

const codeToolTierUnavailable = "ERR-TOOL-TIER-UNAVAILABLE"

// handleToolsCall runs one tools/call request.
//
// Error taxonomy, carried from the earlier implementation: an unknown tool or undecodable
// arguments is a PROTOCOL error (a JSON-RPC error object); a tool that runs and
// fails is an EXECUTION error (isError:true) so the caller sees the owner's own
// instructive message and code and can correct its next call. A policy denial
// surfaces the same way and NAMES WHICH FACE refused, because the remedy is
// edited per face.
func (s *Server) handleToolsCall(ctx context.Context, id json.RawMessage, rawParams json.RawMessage) *rpcResponse {
	if s.opts.Permissions != nil {
		owned, release, err := s.opts.Permissions.beginCall(ctx)
		if err != nil {
			return resultResponse(id, ToolsCallResult{IsError: true, Content: []ContentBlock{textBlock(err.Error())}})
		}
		defer release()
		ctx = owned
	}
	var params ToolsCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return errorResponse(id, codeInvalidParams, "could not parse tools/call params: "+err.Error())
	}
	definition, served := s.definition(params.Name)
	if !served {
		// A family this face does not expose is not listed and not callable.
		// It is reported as an unknown tool, because from this face's caller's
		// point of view it does not exist here.
		return errorResponse(id, codeInvalidParams, fmt.Sprintf(
			"unknown tool %q on tool face %q — call tools/list for the set this face serves",
			params.Name, s.opts.Label))
	}

	arguments := map[string]any{}
	if len(params.Arguments) > 0 {
		if err := json.Unmarshal(params.Arguments, &arguments); err != nil {
			return errorResponse(id, codeInvalidParams, fmt.Sprintf(
				"arguments for %q must be a JSON object: %v", params.Name, err))
		}
	}
	action, _ := arguments["action"].(string)
	if action == "" {
		action = "invoke"
	}

	operationID := string(seam.NewOpaqueID())
	log := s.log().With(seam.LogKeyOperationID, operationID, "call_seq", callSequence.Add(1),
		"face_id", s.opts.FaceID, "family", definition.Name, "action", action)
	if s.opts.ReadPermissionTier == nil {
		return s.refuseUnavailablePermissionTier(id, log, definition.Name, action,
			errors.New("permission mode reader is not configured"))
	}
	permissionTier, tierErr := s.opts.ReadPermissionTier(ctx)
	if tierErr == nil && (!permissionTier.Tier.Valid() || permissionTier.Source != seam.PermissionTierSourceAdminDefault) {
		tierErr = errors.New("permission mode reader did not return a valid Admin default")
	}
	if tierErr != nil {
		return s.refuseUnavailablePermissionTier(id, log, definition.Name, action, tierErr)
	}
	log.Info("tool face permission mode resolved", "receipt", true,
		"decision", "resolved", "tier", permissionTier.Tier,
		"tier_source", permissionTier.Source, "config_revision", permissionTier.ConfigRevision)

	origin := s.Origin()
	// A missing face policy remains a transport wiring refusal. Configured face
	// policies are compatibility allow adapters; the Registry tier gate still
	// runs before the family's per-database PalaceGate.
	decision := s.opts.Policy.Decide(ctx, origin, definition.Name, action, tools.Resource{})
	if !decision.Allow {
		log.Info("tools/call refused by policy", "receipt", true,
			"decision", "denied", "code", decision.Code, "cause", decision.Reason)
		return resultResponse(id, ToolsCallResult{
			IsError: true,
			Content: []ContentBlock{textBlock(fmt.Sprintf(
				"%s: tool face %q refused %q: %s. Edit this face's palace.tool_face families to change it.",
				decision.Code, s.opts.Label, params.Name, decision.Reason))},
		})
	}

	// The face's own identity, exactly. WithOrigin, not WithOriginFallback: a
	// face never inherits another provenance and never borrows the local GUI's.
	ctx = tools.WithOrigin(ctx, origin)
	admitted, roleErr := s.admitted(ctx)
	if roleErr != nil {
		return resultResponse(id, ToolsCallResult{IsError: true, Content: []ContentBlock{textBlock(fmt.Sprintf(
			"%s: tool face %q could not resolve the tools its role %q grants, so %s %s was not run: %v",
			tools.CodeToolRoleDenied, s.opts.Label, s.opts.Role, definition.Name, action, roleErr))}})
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
	// principal and this call's opaque operation id; Model and Route stay empty
	// because the face cannot know the caller's model (contract section 1).
	gate := s.newCallGate(operationID, log)
	ctx = seam.WithPalaceGate(ctx, gate)
	stamp := seam.WriterStamp{Kind: seam.WriterKindToolFace, OperationID: operationID}
	if s.opts.FaceID != "" {
		stamp.Principal = seam.FacePrincipal(s.opts.FaceID)
	}
	ctx = seam.WithWriter(ctx, stamp)

	start := time.Now()
	result, execErr := s.executeSafely(ctx, definition.Name, params.Arguments, operationID)
	duration := time.Since(start)
	tierDenied := execErr == nil && result.IsError && strings.HasPrefix(result.Content, tools.CodeToolTierDenied+":")
	if !tierDenied {
		s.checkGateAsked(log, definition.Name, action, gate, execErr != nil || result.IsError)
	}
	if execErr != nil {
		log.Warn("tools/call failed", "effect", "error_returned_to_caller", "decision", "allowed", "outcome", "error",
			"duration_ms", duration.Milliseconds(), "cause", execErr.Error())
		return resultResponse(id, ToolsCallResult{
			IsError: true,
			Content: []ContentBlock{textBlock(execErr.Error())},
		})
	}

	mapped := s.toolResultCallResult(definition.Name, result)
	log.Debug("tools/call served", "decision", "allowed",
		"outcome", outcomeWord(mapped.IsError), "duration_ms", duration.Milliseconds(),
		"result_bytes", len(result.Content), "blocks", len(mapped.Content))
	return resultResponse(id, mapped)
}

func (s *Server) refuseUnavailablePermissionTier(id json.RawMessage, log *slog.Logger,
	family, action string, cause error) *rpcResponse {
	log.Info("tool face permission mode unavailable", "receipt", true,
		"decision", "denied", "error_code", codeToolTierUnavailable,
		"cause", cause.Error())
	message := fmt.Sprintf("%s: tool face %q could not read Gormlin's permission mode, so %s %s was not run.",
		codeToolTierUnavailable, s.opts.Label, family, action)
	return resultResponse(id, ToolsCallResult{
		IsError: true,
		Content: []ContentBlock{textBlock(message)},
	})
}

// checkGateAsked is the detection half of the fail-closed rule. An
// access-aware family must ask the gate before it touches a service; if one
// returns without asking even once, the effect may already have happened, so
// this can only report it. A call that ended in an error is reported as a
// warning, because a decode or validation failure legitimately ends before the
// family reaches its gate; a call that SUCCEEDED without a decision is an error.
func (s *Server) checkGateAsked(log *slog.Logger, family, _ string, gate *callGate, failed bool) {
	if (family != "palace" && !IsAccessAware(family)) || gate.Decisions() > 0 {
		return
	}
	if failed {
		log.Info("access-aware family ended in an error without asking the face gate", "receipt", true,
			"decision", "none", "note", "expected for a decode or validation failure; a gap if an effect happened")
		return
	}
	log.Error("access-aware family finished a call without asking the face gate", "receipt", true,
		"decision", "none", "note", "the call has already run: this is detection, not prevention")
}

func outcomeWord(isError bool) string {
	if isError {
		return "tool-error"
	}
	return "ok"
}

// Origin is the identity this face stamps on every dispatch. The Kind is the
// tools owner's; the ID is this face's own label, never a
// caller-supplied value.
func (s *Server) Origin() tools.Origin {
	return tools.Origin{Kind: seam.FaceOriginKind, ID: s.opts.Label}
}

// definition returns the served definition for name, or served=false when this
// face's registry does not carry it.
func (s *Server) definition(name string) (tools.ToolDefinition, bool) {
	if s.opts.Registry == nil {
		return tools.ToolDefinition{}, false
	}
	// Retained legacy calls stay dispatchable, but are not advertised.
	for _, def := range s.opts.Registry.Definitions() {
		if def.Name == name {
			return def, true
		}
	}
	return tools.ToolDefinition{}, false
}

// executeSafely dispatches through the registry with a panic guard. The
// registry guards its own handlers too; this second guard is the transport's,
// so a panic anywhere under Run becomes an execution error on this one call
// instead of tearing down the HTTP handler goroutine and the client's
// connection with it.
func (s *Server) executeSafely(ctx context.Context, name string, arguments json.RawMessage, operationID string) (result tools.ToolResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log().Error("tool panicked under the face", "effect", "call_failed", "tool", name, "panic", fmt.Sprint(r))
			result, err = tools.ToolResult{}, fmt.Errorf("tool %q panicked: %v", name, r)
		}
	}()
	if s.opts.Registry == nil {
		return tools.ToolResult{}, fmt.Errorf("tool face %q has no tool registry", s.opts.Label)
	}
	result, err = s.opts.Registry.Run(ctx, tools.ToolCall{
		ID:        operationID,
		Name:      name,
		Arguments: arguments,
	})
	return result, err
}
