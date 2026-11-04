package toolface

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// RoleConversation resolves the conversation that shows a role agent's Ask
// card: that agent's main conversation.
type RoleConversation func(ctx context.Context, role string) (seam.OpaqueID, error)

// FacePermissions late-binds the toolperm authority onto every face registry.
// Faces start before the authority is composed, so until Install runs every
// call is denied with that cause rather than passing ungated.
type FacePermissions struct {
	mu        sync.RWMutex
	authority tools.PermissionAuthority
	risk      tools.MCPRisk
	conv      RoleConversation
}

// NewFacePermissions returns an uninstalled holder.
func NewFacePermissions() *FacePermissions { return &FacePermissions{} }

// Install supplies the authority, the MCP review lookup and the role lookup.
func (p *FacePermissions) Install(a tools.PermissionAuthority, risk tools.MCPRisk, conv RoleConversation) {
	p.mu.Lock()
	p.authority, p.risk, p.conv = a, risk, conv
	p.mu.Unlock()
}

func (p *FacePermissions) installed() (tools.PermissionAuthority, RoleConversation) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.authority, p.conv
}

// Risk is the MCP review lookup the registry needs beside the authority.
func (p *FacePermissions) Risk(server, tool string) toolperm.Risk {
	p.mu.RLock()
	risk := p.risk
	p.mu.RUnlock()
	if risk == nil {
		return toolperm.RiskUnreviewed
	}
	return risk(server, tool)
}

// Evaluate implements tools.PermissionAuthority.
func (p *FacePermissions) Evaluate(req toolperm.Request) toolperm.Verdict {
	a, _ := p.installed()
	if a == nil {
		return toolperm.Verdict{Outcome: toolperm.Deny, Source: "default",
			Reason: "the tool permission authority is not installed yet, so this face call was not run"}
	}
	return a.Evaluate(req)
}

// Ask implements tools.PermissionAuthority.
func (p *FacePermissions) Ask(ctx context.Context, req toolperm.Request, v toolperm.Verdict, intro string) (toolperm.Decision, error) {
	a, _ := p.installed()
	if a == nil {
		return toolperm.Decision{Choice: toolperm.ChoiceDeny, Reason: "the tool permission authority is not installed"}, nil
	}
	return a.Ask(ctx, req, v, intro)
}

// operatorConversation stamps the execution context so an Ask card lands in
// the role agent's main conversation. A lookup failure leaves the context
// without a conversation: a Deny rule still refuses and an Ask refuses with
// "no operator conversation", and the cause is logged here.
func (p *FacePermissions) operatorConversation(ctx context.Context, log *slog.Logger, role string, exec tools.ExecutionContext) tools.ExecutionContext {
	exec.StandingAgentID = seam.OpaqueID(role)
	_, conv := p.installed()
	if conv == nil {
		return exec
	}
	id, err := conv(ctx, role)
	if err != nil || id == "" {
		cause := "empty conversation id"
		if err != nil {
			cause = err.Error()
		}
		log.Warn("tool face role has no main conversation for an Ask card", "effect", "ask_cards_unavailable", "receipt", true, "role", role, "cause", cause)
		return exec
	}
	exec.AcceptedOrigin = &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: id}}
	// Nothing parks: a face call has no model turn to fence.
	exec.EnterTool = func(context.Context, string, bool) (func(context.Context) error, error) { return nil, nil }
	return exec
}
