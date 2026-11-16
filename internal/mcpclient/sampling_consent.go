package mcpclient

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// SamplingConsent is the tool-permission authority whose card asks the person
// before a server runs the agent's model (the same card as an Ask rule).
type SamplingConsent interface {
	Evaluate(toolperm.Request) toolperm.Verdict
	Ask(ctx context.Context, req toolperm.Request, v toolperm.Verdict, intro string) (toolperm.Decision, error)
}

// samplingSubject is the permission subject of a server's sampling request;
// its scope is mcp_server:<name>.
const samplingSubject = "mcp.sample"

// consentFor follows the conversation's access tier: under Full access the
// request runs without asking, like every other tool. Under any other tier
// the person is asked each time, unless their own rule or grant for this
// subject already answers (a deny refuses, an allow they chose runs).
// decision is ran, allowed, denied or refused; why says what decided.
func (r *serverRequests) consentFor(corr *correlation, receipt *requestReceipt, in seam.MCPSamplingRequest) (bool, string, string) {
	execution := corr.call.execution
	if execution.PermissionTier.Tier == seam.PermissionTierFull {
		return true, "ran", "full_access"
	}
	consent := r.consent()
	if consent == nil {
		return false, "refused", "no_permission_card"
	}
	req := toolperm.Request{Subjects: toolperm.SubjectChain("mcp", "sample", "", ""), Agent: string(execution.StandingAgentID),
		Scopes: []string{"mcp_server:" + r.server}, Preview: samplingPreview(in),
		ConversationID: string(corr.conversation), OperationID: string(corr.operation),
		// One card per request: a sampling request is asked about each time.
		ToolCallID: corr.toolCall + "#sampling-" + string(receipt.requestID)}
	verdict := consent.Evaluate(req)
	switch {
	case verdict.Outcome == toolperm.Deny:
		return false, "denied", "rule"
	case verdict.Outcome == toolperm.Allow && (verdict.Source == "rule" || verdict.Source == "grant"):
		return true, "allowed", verdict.Source
	}
	verdict.GrantSubject, verdict.GrantScope = samplingSubject, "mcp_server:"+r.server
	verdict.Source, verdict.Reason = "mcp_sampling", "a server asks to run the agent's model under an access tier below Full"
	intro := fmt.Sprintf("The MCP server %q asks to run this conversation's model once. Its request is shown below as the server wrote it; the reply goes to the server only, and the request counts toward this conversation's usage.", r.server)
	end := corr.call.beginAsking()
	decision, err := consent.Ask(corr.ctx, req, verdict, intro)
	end()
	switch {
	case err != nil:
		return false, "refused", "not_asked"
	case !decision.Allowed:
		return false, "denied", "asked"
	}
	return true, "allowed", "asked"
}

// samplingPreview is what the card shows of the request: its size and the
// message the model would answer, cut to a bound. It is the server's text.
func samplingPreview(in seam.MCPSamplingRequest) string {
	last := in.Messages[len(in.Messages)-1].Text
	if utf8.RuneCountInString(last) > 600 {
		last = string([]rune(last)[:600]) + "..."
	}
	system := "no system prompt"
	if in.SystemPrompt != "" {
		system = fmt.Sprintf("a system prompt of %d characters", utf8.RuneCountInString(in.SystemPrompt))
	}
	return fmt.Sprintf("%d message(s), %s, up to %d tokens. Message to answer: %s", len(in.Messages), system, in.MaxTokens, last)
}
