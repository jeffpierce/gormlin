package mcpgateway

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// configSource is the trusted-source stamp on the config command; it is not an
// operator source, so security patches would still need the operator's card.
const configSource = "mcp-tool"

const (
	statusSettleWait = 5 * time.Second
	statusPollEvery  = 100 * time.Millisecond
)

var configActions = map[string]bool{"add": true, "update": true, "remove": true}

type serverConfigReply struct {
	Action                 string               `json:"action"`
	ServerName             string               `json:"server_name"`
	Outcome                string               `json:"outcome"`
	ConfigRevision         *uint64              `json:"config_revision,omitempty"`
	PreviousConfigRevision uint64               `json:"previous_config_revision"`
	ErrorCode              seam.Code            `json:"error_code,omitempty"`
	Message                string               `json:"message,omitempty"`
	Server                 *seam.MCPServerView  `json:"server,omitempty"`
	Status                 *seam.MCPServerState `json:"status,omitempty"`
	StatusSettled          bool                 `json:"status_settled"`
	ConsumerErrors         []string             `json:"consumer_errors,omitempty"`
}

// handleServerConfig adds, edits or removes one saved MCP server through the
// same whole-list config patch the Admin MCP servers page sends. The manager
// then connects, reconnects or retires the server from the new revision.
func handleServerConfig(ctx context.Context, deps Deps, req request) (tools.ToolResult, error) {
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	exec := tools.ExecutionContextFrom(ctx)
	base := []any{"module", seam.ModuleMCPClient, "receipt", true, "action", req.Action, "server", req.ServerName,
		"actor", exec.StandingAgentID, "operation_id", exec.OperationID, "tool_call_id", exec.ToolCallID}
	if err := primeOnly(ctx, req.Action); err != nil {
		var typed seam.TypedError
		errors.As(err, &typed)
		log.Info("mcp server config refused", append(base, "outcome", "refused", "cause", typed.UnderlyingCause.Type)...)
		return tools.ToolResult{}, err
	}
	if writer, ok := seam.WriterFrom(ctx); ok && writer.Kind == seam.WriterKindToolFace {
		log.Info("mcp server config allowed for tool face", append(base, "outcome", "allowed", "cause", "face_serves_prime",
			"face_id", strings.TrimPrefix(writer.Principal, "face:"), "face_role", writer.FaceRole)...)
	}
	if deps.Config == nil {
		log.Warn("mcp server config unavailable", append(base, "outcome", "refused", "cause", "config_control_missing")...)
		return tools.ToolResult{}, errors.New("MCP server configuration is unavailable on this host")
	}
	if req.ServerName == "" {
		return tools.ToolResult{}, errors.New("server_name is required")
	}
	in, hasInput, err := decodeServerConfig(req.ServerConfig)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if req.Action == "remove" && hasInput {
		return tools.ToolResult{}, errors.New("remove takes only server_name")
	}
	view, err := deps.Config.ReadConfig(ctx)
	if err != nil {
		log.Warn("mcp server config read failed", append(base, "outcome", "failed", "cause", err.Error())...)
		return tools.ToolResult{}, err
	}
	patches, err := editServerList(view.MCPServers, req.Action, req.ServerName, in, hasInput)
	if err != nil {
		log.Info("mcp server config refused", append(base, "outcome", "refused", "cause", "edit_invalid", "config_revision", view.Revision, "detail", err.Error())...)
		return tools.ToolResult{}, err
	}
	cmd := seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: view.Revision,
		Patch: seam.ConfigPatch{MCPServers: &patches}, Source: configSource}
	base = append(base, "command_id", cmd.CommandID, "expected_revision", view.Revision, "servers_after", len(patches))
	receipt, err := deps.Config.ApplyConfig(ctx, cmd)
	if err != nil {
		log.Warn("mcp server config apply failed", append(base, "outcome", "failed", "cause", err.Error())...)
		return tools.ToolResult{}, err
	}
	reply := serverConfigReply{Action: req.Action, ServerName: req.ServerName, Outcome: receipt.Outcome, ConfigRevision: receipt.ResultingRevision,
		PreviousConfigRevision: receipt.ObservedRevision, ErrorCode: receipt.ErrorCode, Message: receipt.Message, ConsumerErrors: receipt.ConsumerErrors}
	if receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		log.Info("mcp server config rejected", append(base, "outcome", receipt.Outcome, "error_code", receipt.ErrorCode, "cause", receipt.Message)...)
		result, jsonErr := tools.JSONResult(reply)
		result.IsError = true
		return result, jsonErr
	}
	if saved, readErr := deps.Config.ReadConfig(ctx); readErr == nil {
		for i := range saved.MCPServers {
			if saved.MCPServers[i].Name == req.ServerName {
				entry := saved.MCPServers[i]
				reply.Server = &entry
			}
		}
	}
	reply.Status, reply.StatusSettled = settledStatus(ctx, deps.Gateway, req.ServerName, *receipt.ResultingRevision, req.Action == "remove")
	state := "absent"
	if reply.Status != nil {
		state = reply.Status.State
	}
	log.Info("mcp server config applied", append(base, "outcome", "applied", "config_revision", *receipt.ResultingRevision,
		"status_state", state, "status_settled", reply.StatusSettled, "consumer_errors", len(receipt.ConsumerErrors))...)
	return tools.JSONResult(reply)
}

// primeOnly follows the rule for changing which agents exist
// (tools/standingagent lifecycle): only Prime may change saved MCP servers.
// The caller is the execution's standing agent, and a tool face runs as the
// role it serves, so a face serving Prime is Prime here (project lead,
// gormlin:158, 2026-11-22) and a face serving any other role is refused. The
// operator's choice to configure the face for Prime and to enable this tool's
// family is what lets the call reach this check at all.
func primeOnly(ctx context.Context, action string) error {
	if tools.ExecutionContextFrom(ctx).StandingAgentID == seam.StandingAgentID {
		return nil
	}
	cause := "only_prime_may_configure_mcp_servers"
	return seam.TypedError{Code: seam.CodeAgentProtected, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         string(seam.CodeAgentProtected) + ": only Prime (" + string(seam.StandingAgentID) + ") can " + action + " an MCP server. Ask Prime to do it.",
		UnderlyingCause: seam.UnderlyingCause{Source: "tools.mcpgateway", Type: cause}}
}

// settledStatus reads the manager until it has taken the new revision for the
// server (and is no longer connecting), or the server is gone after remove.
// It returns the last observation and whether it settled within the wait.
func settledStatus(ctx context.Context, gateway seam.MCPGateway, name string, revision uint64, removed bool) (*seam.MCPServerState, bool) {
	if gateway == nil {
		return nil, false
	}
	deadline := time.Now().Add(statusSettleWait)
	var last *seam.MCPServerState
	for {
		if states, err := gateway.Status(ctx); err == nil {
			last = nil
			for i := range states {
				if states[i].Name == name {
					state := states[i]
					last = &state
				}
			}
			if removed && last == nil {
				return nil, true
			}
			if !removed && last != nil && last.ConfigRevision >= revision && last.State != "connecting" {
				return last, true
			}
		}
		if time.Now().After(deadline) {
			return last, false
		}
		select {
		case <-ctx.Done():
			return last, false
		case <-time.After(statusPollEvery):
		}
	}
}
