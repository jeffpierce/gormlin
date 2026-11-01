package main

import (
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/conversation"
)

// operatorPromptProbe names the first operator prompt that is open right now:
// a WebMCP consent or interaction, a policy hold awaiting a ruling, or an
// ask_user question. computer_use input is refused while one is open, so an
// agent cannot answer a prompt addressed to the operator.
func operatorPromptProbe(questions *askuser.Service, browser *browserWiring) computeruse.PromptProbe {
	return func() string {
		if browser != nil && browser.webmcp != nil && browser.webmcp.OperatorPromptOpen() {
			return "webmcp_consent"
		}
		if conversation.PolicyRulingsPending() > 0 {
			return "policy_hold"
		}
		if questions != nil && len(questions.Pending()) > 0 {
			return "ask_user"
		}
		return ""
	}
}
