// Split from tools_call.go for the 300-line bound: the call path's steps are
// there; the refusals, the action reading, the gate-asked detection and the
// guarded dispatch they use are here. tools_call.go's header covers both.
package toolface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
)

// invalidParams is the protocol error for a call this face cannot route.
func invalidParams(message string) *jsonrpc.Error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: message}
}

// faceRefusal is an execution error the face writes itself.
func (s *Server) faceRefusal(family, text string) callOutcome {
	result := tools.TextResult(text)
	result.IsError = true
	return callOutcome{family: family, result: result, faceText: true}
}

// resolvePermissionTier reads the live operator mode for this one call. Only a
// valid tier whose source is the Admin default is accepted; anything else
// refuses the call closed rather than guessing a tier.
func (s *Server) resolvePermissionTier(ctx context.Context, log *slog.Logger, family, action string) (seam.ResolvedPermissionTier, *callOutcome) {
	if s.opts.ReadPermissionTier == nil {
		refused := s.refuseUnavailablePermissionTier(log, family, action,
			errors.New("permission mode reader is not configured"))
		return seam.ResolvedPermissionTier{}, &refused
	}
	permissionTier, tierErr := s.opts.ReadPermissionTier(ctx)
	if tierErr == nil && (!permissionTier.Tier.Valid() || permissionTier.Source != seam.PermissionTierSourceAdminDefault) {
		tierErr = errors.New("permission mode reader did not return a valid Admin default")
	}
	if tierErr != nil {
		refused := s.refuseUnavailablePermissionTier(log, family, action, tierErr)
		return seam.ResolvedPermissionTier{}, &refused
	}
	log.Info("tool face permission mode resolved", "receipt", true,
		"decision", "resolved", "tier", permissionTier.Tier,
		"tier_source", permissionTier.Source, "config_revision", permissionTier.ConfigRevision)
	return permissionTier, nil
}

func (s *Server) refuseUnavailablePermissionTier(log *slog.Logger, family, action string, cause error) callOutcome {
	log.Info("tool face permission mode unavailable", "receipt", true,
		"decision", "denied", "error_code", codeToolTierUnavailable,
		"cause", cause.Error())
	return s.faceRefusal(family, fmt.Sprintf("%s: tool face %q could not read Gormlin's permission mode, so %s %s was not run.",
		codeToolTierUnavailable, s.opts.Label, family, action))
}

// callActions reads the action a call names. The first value is the one the
// face's policy question and refusal sentences use: the top-level "action", or
// "invoke". The second is the one its records carry: for the consolidated
// palace tool, the action nested in "request" when the arguments name one,
// because its top-level arguments carry no action. Only the action name is
// read; no other argument value reaches a record.
func callActions(family string, arguments map[string]any) (action, recorded string) {
	action, _ = arguments["action"].(string)
	if action == "" {
		action = "invoke"
	}
	recorded = action
	if family != toolspalace.FamilyName {
		return action, recorded
	}
	if request, ok := arguments["request"].(map[string]any); ok {
		if nested, _ := request["action"].(string); nested != "" {
			recorded = nested
		}
	}
	return action, recorded
}

// mappedBlockCount is how many content blocks the result maps to: its blocks,
// or one text block for a result that carries only its text rendering.
func mappedBlockCount(result tools.ToolResult) int {
	if len(result.Blocks) > 0 {
		return len(result.Blocks)
	}
	if result.Content != "" {
		return 1
	}
	return 0
}

// checkGateAsked is the detection half of the fail-closed rule. An
// access-aware family must ask the gate before it touches a service; if one
// returns without asking even once, the effect may already have happened, so
// this can only report it. A call that ended in an error is reported as a
// warning, because a decode or validation failure legitimately ends before the
// family reaches its gate; a call that SUCCEEDED without a decision is an error.
func (s *Server) checkGateAsked(log *slog.Logger, family, _ string, gate *callGate, failed bool) {
	if (family != toolspalace.FamilyName && !IsAccessAware(family)) || gate.Decisions() > 0 {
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
// instead of tearing down the serving goroutine and the client's connection
// with it.
func (s *Server) executeSafely(ctx context.Context, log *slog.Logger, name string, arguments json.RawMessage, operationID string) (result tools.ToolResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("tool panicked under the face", "effect", "call_failed", "tool", name, "panic", fmt.Sprint(r))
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
