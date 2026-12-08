package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// approvalVerdict is the tier's answer to one native approval. Cause is set on
// every denial and is carried into the receipt evidence the transcript shows.
type approvalVerdict struct {
	grant bool
	cause string
}

type approvalParams struct {
	Cwd       string                     `json:"cwd"`
	GrantRoot string                     `json:"grantRoot"`
	Changes   map[string]json.RawMessage `json:"fileChanges"`
	Perms     json.RawMessage            `json:"permissions"`
}

type permissionsRequest struct {
	FileSystem struct {
		Read    []string `json:"read"`
		Write   []string `json:"write"`
		Entries []struct {
			Access string `json:"access"`
			Path   struct {
				Type string `json:"type"`
				Path string `json:"path"`
			} `json:"path"`
		} `json:"entries"`
	} `json:"fileSystem"`
	Network struct {
		Enabled bool `json:"enabled"`
	} `json:"network"`
}

// decideNativeApproval grants within the conversation tier and denies outside it.
func decideNativeApproval(tier seam.PermissionTier, workspace, method string, params json.RawMessage) approvalVerdict {
	switch tier {
	case seam.PermissionTierFull:
		return approvalVerdict{grant: true}
	case seam.PermissionTierPlan:
		return approvalVerdict{cause: "plan tier is read-only; native " + method + " needs the project or full tier"}
	case seam.PermissionTierProject:
	default:
		return approvalVerdict{cause: fmt.Sprintf("no valid permission tier (%q)", tier)}
	}
	var p approvalParams
	if err := json.Unmarshal(params, &p); err != nil {
		return approvalVerdict{cause: "approval request shape unreadable: " + err.Error()}
	}
	switch method {
	case appserver.ReqCommandExecApproval, appserver.ReqExecCommandApproval:
		if !withinWorkspace(workspace, p.Cwd) {
			return approvalVerdict{cause: "project tier runs commands only with cwd inside the conversation workspace"}
		}
	case appserver.ReqFileChangeApproval, appserver.ReqApplyPatchApproval:
		if p.GrantRoot != "" {
			return nativeWorkspaceGrant(workspace, p.GrantRoot)
		}
		paths, err := nativeFileApprovalPaths(p)
		if err != nil {
			return approvalVerdict{cause: err.Error()}
		}
		if len(paths) == 0 {
			return approvalVerdict{cause: "file change approval named no path to check against the workspace"}
		}
		for _, path := range paths {
			if v := nativeWorkspaceWrite(workspace, path); !v.grant {
				return v
			}
		}
	case appserver.ReqPermissionsApproval:
		var req permissionsRequest
		if err := json.Unmarshal(p.Perms, &req); err != nil {
			return approvalVerdict{cause: "permission request shape unreadable: " + err.Error()}
		}
		if req.Network.Enabled {
			return approvalVerdict{cause: "project tier does not grant network access"}
		}
		// Both legacy write roots and entry grants can authorize descendants.
		for _, path := range req.FileSystem.Write {
			return nativeWorkspaceGrant(workspace, path)
		}
		for _, path := range req.FileSystem.Read {
			if !withinWorkspace(workspace, path) {
				return approvalVerdict{cause: "project tier grants filesystem access only to paths inside the conversation workspace"}
			}
		}
		for _, entry := range req.FileSystem.Entries {
			if entry.Path.Type != "path" || !withinWorkspace(workspace, entry.Path.Path) {
				return approvalVerdict{cause: "project tier grants filesystem access only to paths inside the conversation workspace"}
			}
			if entry.Access != "read" {
				return nativeWorkspaceGrant(workspace, entry.Path.Path)
			}
		}
	}
	return approvalVerdict{grant: true}
}

func withinWorkspace(workspace, path string) bool {
	if workspace == "" || path == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(workspace), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// nativeApprovalResult builds the installed-schema reply for a verdict. Full
// grants for the session; project grants once so each action is re-checked.
func nativeApprovalResult(tier seam.PermissionTier, method string, params json.RawMessage, v approvalVerdict) any {
	switch method {
	case appserver.ReqCommandExecApproval, appserver.ReqFileChangeApproval:
		switch {
		case !v.grant:
			return map[string]string{"decision": "decline"}
		case tier == seam.PermissionTierFull:
			return map[string]string{"decision": "acceptForSession"}
		}
		return map[string]string{"decision": "accept"}
	case appserver.ReqExecCommandApproval, appserver.ReqApplyPatchApproval:
		switch {
		case !v.grant:
			return map[string]string{"decision": "denied"}
		case tier == seam.PermissionTierFull:
			return map[string]string{"decision": "approved_for_session"}
		}
		return map[string]string{"decision": "approved"}
	default: // appserver.ReqPermissionsApproval
		if !v.grant {
			return map[string]any{"permissions": map[string]any{}, "scope": "turn", "strictAutoReview": false}
		}
		var p approvalParams
		_ = json.Unmarshal(params, &p)
		scope := "turn"
		if tier == seam.PermissionTierFull {
			scope = "session"
		}
		return map[string]any{"permissions": p.Perms, "scope": scope, "strictAutoReview": false}
	}
}

// answerNativeApproval replies to one approval by the dispatch's frozen tier
// and returns the receipt status the transcript evidence carries.
func answerNativeApproval(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, msg InboundMessage) string {
	tier := req.PermissionTier.Tier
	v := decideNativeApproval(tier, req.WorkspaceRoot, msg.Method, msg.Params)
	if tier == seam.PermissionTierProject {
		v = approvalVerdict{cause: "Project-mode native tools cannot escalate beyond the active permission profile"}
	}
	if v.grant { // a tier refusal needs no operator card
		if refused, cause := consultPermission(ctx, req, msg); refused {
			v = approvalVerdict{cause: "permission authority refused: " + cause}
		}
	}
	status := "granted_" + string(tier)
	if !v.grant {
		status = "denied_" + string(tier) + ": " + v.cause
	}
	log.Info("codex: native approval answered by tier", "module", "provider.codex", "receipt", true,
		"method", msg.Method, "tier", tier, "tier_source", req.PermissionTier.Source,
		"config_revision", req.PermissionTier.ConfigRevision, "grant", v.grant, "cause", v.cause)
	msg.Reply(nativeApprovalResult(tier, msg.Method, msg.Params, v), nil)
	return status
}

// answerElicitation puts an MCP elicitation to the operator through the
// dispatch's ask_user control; it never accepts on the operator's behalf.
func answerElicitation(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, msg InboundMessage) string {
	var p struct {
		ServerName string `json:"serverName"`
		Message    string `json:"message"`
		URL        string `json:"url"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	host := req.HostTools
	if host == nil || host.Execute == nil || host.WaitForOperator == nil || !host.WaitForOperator("ask_user") || !hasAskUser(host.Definitions) {
		log.Warn("codex: MCP elicitation cannot reach the operator", "module", "provider.codex", "cause_type", "ask_user_unavailable", "effect", "elicitation auto-cancelled")
		msg.Reply(map[string]any{"action": "cancel"}, nil)
		return "elicitation_cancelled: no operator control is available to answer it"
	}
	question := "MCP server " + p.ServerName + " asks: " + p.Message
	if p.URL != "" {
		question += " (it wants you to open a link; Gormlin does not open it)"
	}
	args, err := json.Marshal(map[string]any{"question": question,
		"options": []map[string]string{{"label": "Allow", "description": "Accept with no extra fields"}, {"label": "Decline", "description": "Refuse the request"}}})
	if err != nil {
		msg.Reply(nil, err)
		return "elicitation_failed: " + err.Error()
	}
	result, err := host.Execute(ctx, seam.ToolCall{ID: seam.NewOpaqueID(), Name: "ask_user", Arguments: args})
	var answer askUserResult
	if err != nil || result.IsError || !decodeAskUserResult(result.Content, &answer) {
		log.Warn("codex: MCP elicitation operator answer unavailable", "module", "provider.codex", "cause_type", "ask_user_failed", "effect", "elicitation auto-cancelled")
		msg.Reply(map[string]any{"action": "cancel"}, nil)
		return "elicitation_cancelled: the operator answer was unavailable"
	}
	if answer.Outcome == "selected" && len(answer.Labels) == 1 && answer.Labels[0] == "Allow" {
		msg.Reply(map[string]any{"action": "accept", "content": map[string]any{}}, nil)
		return "elicitation_accepted_by_operator"
	}
	msg.Reply(map[string]any{"action": "decline"}, nil)
	return "elicitation_declined_by_operator"
}
