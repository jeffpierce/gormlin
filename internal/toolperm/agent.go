package toolperm

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AgentRequest is an agent asking before an action it judges dangerous or
// destructive. Subject names what it is about to do in the same terms a rule
// uses ("fs.delete", "exec.run", "mcp.remote.ticketron.board_archive").
type AgentRequest struct {
	Subject string
	// Scope is the target in rule terms; empty means no specific target.
	Scope   string
	Summary string
}

// AgentAnswer is what the agent is told. Remembered is "", "conversation" or
// "always" when an earlier decision already covered the request.
type AgentAnswer struct {
	Allowed    bool
	Choice     Choice
	Remembered string
	Reason     string
}

// AskForAgent answers an agent's own permission request. A deny rule refuses;
// a live conversation grant or an always-allow rule answers yes without a
// card, so the agent is not asked twice; otherwise the card is raised and the
// operator's choice is remembered at the level they picked. The caller owns
// the operator-wait lifetime around this call.
func (a *Authority) AskForAgent(ctx context.Context, base Request, ask AgentRequest) (AgentAnswer, error) {
	scope := strings.TrimSpace(ask.Scope)
	if scope == "" {
		scope = "*"
	}
	rule := seam.PermissionRule{Subject: strings.TrimSpace(ask.Subject), Agent: agentOrStar(base.Agent), Scope: scope, Level: seam.PermissionAsk}
	if err := config.ValidatePermissionRule(rule); err != nil {
		return AgentAnswer{}, fmt.Errorf("the request names an invalid subject or scope: %w", err)
	}
	req := base
	req.Subjects = agentSubjectChain(rule.Subject)
	req.Scopes = nil
	if scope != "*" {
		req.Scopes = []string{scope}
	}
	verdict := a.Evaluate(req)
	switch {
	case verdict.Outcome == Deny:
		return AgentAnswer{Choice: ChoiceDeny, Reason: verdict.Reason}, nil
	case verdict.Source == "grant":
		return AgentAnswer{Allowed: true, Remembered: "conversation"}, nil
	case verdict.Source == "rule" && verdict.Outcome == Allow:
		return AgentAnswer{Allowed: true, Remembered: "always"}, nil
	}
	// Remember exactly the target the agent asked about, not the matched rule scope.
	verdict.GrantScope = scope
	verdict.Source, verdict.Reason = "agent", "the agent asked before acting"
	decision, err := a.Ask(ctx, req, verdict, "The agent asks before it acts: "+ask.Summary)
	if err != nil {
		return AgentAnswer{}, err
	}
	return AgentAnswer{Allowed: decision.Allowed, Choice: decision.Choice, Reason: decision.Reason}, nil
}

// agentSubjectChain is the chain for a subject the agent named: itself, its
// family, then "*".
func agentSubjectChain(subject string) []string {
	chain := []string{subject}
	if family, _, found := strings.Cut(subject, "."); found {
		chain = append(chain, family)
	}
	return append(chain, "*")
}
