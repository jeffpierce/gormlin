package anthropic

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each documented recovery has its own replay budget, so one cannot use up
// another's: at most one max_tokens lowering and at most two thinking replays
// (drop_block, then strip) per dispatch. Every replay follows an HTTP 400 that
// Anthropic returned before generating anything, so none can duplicate output.
var replayBudget = map[string]int{"max_tokens": 1, "thinking": 2}

// sendPlan is how this attempt's body differs from the encoded request.
type sendPlan struct {
	dropBlock bool // thinking.block_binding drop_block + beta header
	strip     bool // every replayed thinking block removed
	maxTokens int  // lowered max_tokens; 0 keeps the encoded value
	stripped  int  // thinking blocks the strip removed (applied plans only)
}

// sendResult is one attempt's send: a non-2xx evidence row and error, or a
// transport error. applied is what that attempt actually carried.
type sendResult struct {
	ev      seam.Evidence
	perr    error
	err     error
	wire    []byte
	trace   *sendTrace
	applied sendPlan
}

// outputLimits retains the exact route-generation/model evidence for a limit
// learned from Anthropic, using the same scope as preserved-thinking recovery.
var outputLimits sync.Map

var maxTokensRejection = regexp.MustCompile(`max_tokens: (\d+) > (\d+)`)

// applySendPlan rewrites the encoded body for one attempt. A drop_block plan on
// a request without thinking cannot apply and is reported as not applied.
func applySendPlan(body []byte, plan sendPlan) ([]byte, string, sendPlan) {
	wire, applied := body, sendPlan{}
	if plan.maxTokens > 0 {
		if lowered, ok := withMaxTokens(wire, plan.maxTokens); ok {
			wire, applied.maxTokens = lowered, plan.maxTokens
		}
	}
	if plan.strip {
		if stripped, removed, ok := withoutThinkingBlocks(wire); ok {
			wire, applied.strip, applied.stripped = stripped, true, removed
		}
		return wire, "", applied
	}
	if plan.dropBlock {
		if dropping, ok := withDropBlock(wire); ok {
			return dropping, thinkingBindingBeta, sendPlan{dropBlock: true, maxTokens: applied.maxTokens}
		}
	}
	return wire, "", applied
}

// nextSendPlan names the documented recovery for a rejection, or "" for none,
// and which replay budget it spends ("thinking" or "max_tokens").
// canDropBlock says the rejected body carries a thinking config the drop_block
// control can sit beside; without one the strip recovery is the only option.
func nextSendPlan(plan sendPlan, status int, perr error, binding seam.BindingCoordinate, canDropBlock bool) (sendPlan, string, string) {
	provider, ok := perr.(*providerError)
	if !ok || status != http.StatusBadRequest {
		return plan, "", ""
	}
	if plan.dropBlock && betaRejected(provider.bodyPrefix) {
		rememberBindingMode(binding, "strip")
		return sendPlan{strip: true, maxTokens: plan.maxTokens}, "thinking_binding_beta_refused_strip_thinking", "thinking"
	}
	switch thinkingBindingRejection(provider.bodyPrefix) {
	case "conversation":
		remembered := rememberedBindingMode(binding)
		if !plan.dropBlock && !plan.strip && canDropBlock && remembered != "strip" {
			rememberBindingMode(binding, "drop_block")
			return sendPlan{dropBlock: true, maxTokens: plan.maxTokens}, "thinking_bound_to_changed_prefix_drop_block", "thinking"
		}
		if remembered == "" {
			// No thinking config to carry drop_block (thinking unobserved, or
			// agent "off"), but the check is enforced here: remember it so later
			// requests omit stale completed-turn thinking up front.
			rememberBindingMode(binding, "enforced")
		}
		if !plan.strip {
			return sendPlan{strip: true, maxTokens: plan.maxTokens}, "thinking_bound_to_changed_prefix_strip_thinking", "thinking"
		}
	case "signature":
		if !plan.strip {
			return sendPlan{strip: true, maxTokens: plan.maxTokens}, "thinking_signature_invalid_strip_thinking", "thinking"
		}
	}
	_, message := providerErrorMessage(provider.bodyPrefix)
	if match := maxTokensRejection.FindStringSubmatch(message); len(match) == 3 {
		limit, err := strconv.Atoi(match[2])
		if err == nil && limit > 0 && (plan.maxTokens == 0 || limit < plan.maxTokens) {
			if recoveryScopeComplete(binding) {
				outputLimits.Store(recoveryKey(binding), limit)
			}
			next := sendPlan{dropBlock: plan.dropBlock, strip: plan.strip, maxTokens: limit}
			return next, "max_tokens_above_model_output_limit_lowered", "max_tokens"
		}
	}
	return plan, "", ""
}

// withMaxTokens lowers max_tokens, keeping any budget_tokens below it as
// Anthropic requires (half the new ceiling, or thinking omitted when the
// ceiling is below the 1024-token budget minimum).
func withMaxTokens(body []byte, limit int) ([]byte, bool) {
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil {
		return body, false
	}
	var current int
	if json.Unmarshal(request["max_tokens"], &current) != nil || current <= limit {
		return body, false
	}
	request["max_tokens"] = json.RawMessage(strconv.Itoa(limit))
	var thinking struct {
		Type         string `json:"type"`
		BudgetTokens int    `json:"budget_tokens"`
	}
	if raw := request["thinking"]; len(raw) > 0 && json.Unmarshal(raw, &thinking) == nil &&
		thinking.Type == "enabled" && thinking.BudgetTokens >= limit {
		budget := limit / 2
		if budget < 1024 || budget >= limit {
			delete(request, "thinking")
		} else {
			request["thinking"] = json.RawMessage(`{"type":"enabled","budget_tokens":` + strconv.Itoa(budget) + `}`)
		}
	}
	out, err := json.Marshal(request)
	if err != nil {
		return body, false
	}
	return out, true
}
