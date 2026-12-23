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
	mu           sync.RWMutex
	authority    tools.PermissionAuthority
	risk         tools.MCPRisk
	conv         RoleConversation
	closing      bool
	calls        map[uint64]context.CancelFunc
	nextCall     uint64
	callsChanged chan struct{}
}

// NewFacePermissions returns an uninstalled holder.
func NewFacePermissions() *FacePermissions { return &FacePermissions{} }

// Install supplies the authority, the MCP review lookup and the role lookup.
func (p *FacePermissions) Install(a tools.PermissionAuthority, risk tools.MCPRisk, conv RoleConversation) {
	p.mu.Lock()
	p.authority, p.risk, p.conv = a, risk, conv
	p.mu.Unlock()
}

func (p *FacePermissions) installed() (tools.PermissionAuthority, RoleConversation, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closing {
		return nil, p.conv, true
	}
	return p.authority, p.conv, false
}
func (p *FacePermissions) ResumeAfterDeclinedClose() { p.mu.Lock(); p.closing = false; p.mu.Unlock() }

var _ tools.PathRuleAuthority = (*FacePermissions)(nil)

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
	a, _, closing := p.installed()
	if closing {
		return toolperm.Verdict{Outcome: toolperm.Deny, Source: "default", Reason: "the application is closing, so this face call was not run"}
	}
	if a == nil {
		return toolperm.Verdict{Outcome: toolperm.Deny, Source: "default",
			Reason: "the tool permission authority is not installed yet, so this face call was not run"}
	}
	return a.Evaluate(req)
}

// PathScopes implements tools.PathRuleAuthority. With no authority there is
// nothing to walk: Evaluate refused the call.
func (p *FacePermissions) PathScopes(g *seam.OperatorGrantSnapshot, req toolperm.Request) []string {
	a, _, _ := p.installed()
	if rules, ok := a.(tools.PathRuleAuthority); ok {
		return rules.PathScopes(g, req)
	}
	return nil
}

// ClosingRules implements tools.PathRuleAuthority as PathScopes does.
func (p *FacePermissions) ClosingRules(g *seam.OperatorGrantSnapshot, req toolperm.Request) []toolperm.ClosingRule {
	a, _, _ := p.installed()
	if rules, ok := a.(tools.PathRuleAuthority); ok {
		return rules.ClosingRules(g, req)
	}
	return nil
}

// Ask implements tools.PermissionAuthority.
func (p *FacePermissions) Ask(ctx context.Context, req toolperm.Request, v toolperm.Verdict, intro string) (toolperm.Decision, error) {
	a, _, closing := p.installed()
	if closing {
		return toolperm.Decision{Choice: toolperm.ChoiceDeny, Reason: "the application is closing; this face call was not run"}, nil
	}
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
	_, conv, _ := p.installed()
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
