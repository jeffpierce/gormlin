package tools

import (
	"context"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// CodeToolPermissionDenied marks a call the permission authority refused: an
// operator rule, a declined Ask card, or an Ask that could not be raised.
const CodeToolPermissionDenied = "ERR-TOOL-PERMISSION-DENIED"

// PermissionAuthority is the operator's permission decision point. Registry.Run
// consults it after the permission tier has admitted a call.
type PermissionAuthority interface {
	Evaluate(toolperm.Request) toolperm.Verdict
	Ask(ctx context.Context, req toolperm.Request, v toolperm.Verdict, intro string) (toolperm.Decision, error)
}

// MCPRisk classifies a remote MCP tool from its reviewed descriptor row; a tool
// with no row is toolperm.RiskUnreviewed.
type MCPRisk func(server, tool string) toolperm.Risk

// SetPermissions installs the permission authority and the MCP review lookup.
// Both are required together: a remote call cannot be classified without the
// lookup, and an unclassified call must not pass as reviewed.
func (r *Registry) SetPermissions(authority PermissionAuthority, risk MCPRisk) {
	r.mu.Lock()
	r.permission, r.mcpRisk = authority, risk
	r.mu.Unlock()
}

// admitPermission returns nil to run the call or the refusal to return.
func (r *Registry) admitPermission(ctx context.Context, call ToolCall, execution ExecutionContext, origin Origin,
	family, action string, args map[string]any, resource Resource) *ToolResult {
	r.mu.RLock()
	authority, risk := r.permission, r.mcpRisk
	r.mu.RUnlock()
	if authority == nil {
		return nil
	}
	req := toolperm.Request{Agent: string(execution.StandingAgentID), Preview: callPreview(call.Name, args),
		ConversationID: origin.ConversationID, OperationID: origin.OperationID, ToolCallID: call.ID}
	if family == "mcp" && action == "call" {
		server, tool := resource.Secondary, resource.Primary
		req.Subjects = toolperm.SubjectChain(family, action, server, tool)
		if risk == nil {
			return refusal(call.ID, "remote MCP tools cannot be classified: no review lookup is installed")
		}
		req.Risk = risk(server, tool)
	} else if family == "mcp" && toolperm.ReadsMCPServerContent(action) {
		req.Subjects = toolperm.SubjectChain(family, action, resource.Secondary, "")
	} else {
		req.Subjects = toolperm.SubjectChain(family, action, "", "")
	}
	req.Scopes = permissionScopes(resource, origin.WorkspaceRoots)
	return settlePermission(ctx, authority, execution, call, req, authority.Evaluate(req))
}

func settlePermission(ctx context.Context, authority PermissionAuthority, execution ExecutionContext, call ToolCall, req toolperm.Request, verdict toolperm.Verdict) *ToolResult {
	switch verdict.Outcome {
	case toolperm.Allow:
		slog.DebugContext(ctx, "tool permission allowed", "module", "tools", "operation_id", req.OperationID,
			"tool_call_id", call.ID, "subject", req.Subject(), "scopes", req.Scopes, "source", verdict.Source, "rule", verdict.RuleKey,
			"config_revision", verdict.Revision)
		return nil
	case toolperm.Deny:
		slog.InfoContext(ctx, "tool permission denied", "module", "tools", "receipt", true, "operation_id", req.OperationID,
			"tool_call_id", call.ID, "subject", req.Subject(), "scopes", req.Scopes, "rule", verdict.RuleKey, "config_revision", verdict.Revision)
		return refusal(call.ID, verdict.Reason)
	}
	if execution.EnterTool == nil || execution.AcceptedOrigin == nil {
		slog.InfoContext(ctx, "tool permission ask could not be raised", "module", "tools", "receipt", true, "effect", "the call was refused", "operation_id", req.OperationID,
			"tool_call_id", call.ID, "subject", req.Subject(), "cause", "no_operator_conversation")
		return refusal(call.ID, verdict.Reason+", and this call has no operator conversation to ask")
	}
	complete, err := execution.EnterTool(ctx, call.ID, true)
	if err != nil {
		result := errorToolResultFromError(call.ID, err)
		return &result
	}
	decision, askErr := authority.Ask(ctx, req, verdict, "")
	if doneErr := safeToolCompletion(complete, ctx); askErr == nil && doneErr != nil {
		askErr = doneErr
	}
	if askErr != nil {
		result := errorToolResultFromError(call.ID, askErr)
		return &result
	}
	if !decision.Allowed {
		return refusal(call.ID, decision.Reason)
	}
	return nil
}

func refusal(callID, reason string) *ToolResult {
	result := errorToolResult(callID, CodeToolPermissionDenied+": "+reason)
	return &result
}

// permissionScopes turns the call's bounded resource into rule scopes.
func permissionScopes(resource Resource, roots []string) []string {
	var scopes []string
	switch resource.Kind {
	case "path":
		for _, raw := range []string{resource.Primary, resource.Secondary} {
			if path := scopePath(raw, roots); path != "" && (raw != "" || resource.Primary == "") {
				scopes = append(scopes, "path:"+path)
			}
		}
	case "process":
		// A command's target is the folder it runs in.
		if path := scopePath(resource.Secondary, roots); path != "" {
			scopes = append(scopes, "path:"+path)
		}
	case "url":
		if parsed, err := url.Parse(resource.Primary); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			scopes = append(scopes, "origin:"+strings.ToLower(parsed.Scheme+"://"+parsed.Host))
		}
	case "mcp":
		if resource.Secondary != "" {
			scopes = append(scopes, "mcp_server:"+resource.Secondary)
		}
	case "database":
		if resource.Primary != "" {
			scopes = append(scopes, "palace_db:"+resource.Primary)
		}
	}
	return scopes
}

// scopePath resolves a path target the way the tier does (symlinks followed),
// so a rule on a folder cannot be sidestepped by a link into it. A target that
// cannot be resolved is matched lexically rather than skipped.
func scopePath(raw string, roots []string) string {
	if strings.TrimSpace(raw) == "" && len(roots) == 0 {
		return ""
	}
	if path, err := resolveResourcePath(raw, roots); err == nil {
		return path
	}
	if !filepath.IsAbs(raw) && len(roots) > 0 {
		raw = filepath.Join(roots[0], raw)
	}
	if abs, err := filepath.Abs(filepath.Clean(raw)); err == nil {
		return abs
	}
	return ""
}
