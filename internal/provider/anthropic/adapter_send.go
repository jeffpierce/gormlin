package anthropic

import (
	"context"
	"encoding/json"
	"log/slog"
	"mime"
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

// sendResult is the final attempt: a 2xx response for the caller to decode, a
// non-2xx evidence row and error, or a transport error. applied is what that
// final attempt actually carried.
type sendResult struct {
	resp    *http.Response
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

// sendWithRecovery sends the encoded body and replays it when Anthropic rejects
// it for a reason the vendor documents a fix for: an invalidated replayed
// thinking block (drop_block, then strip) or a max_tokens above the model's
// output limit (lowered to that limit). The usage effect marker runs once.
func (a *Adapter) sendWithRecovery(ctx context.Context, log *slog.Logger, req seam.DispatchRequest,
	cred seam.HTTPCredentialHandle, body []byte, encoded []seam.RequestAdjustment, beforeEffect func(context.Context) error) sendResult {
	account, model := string(req.Binding.AccountID), req.Binding.VendorModelID
	plan := sendPlan{dropBlock: rememberedBindingMode(req.Binding) == "drop_block"}
	if limit, ok := outputLimits.Load(recoveryKey(req.Binding)); ok && recoveryScopeComplete(req.Binding) {
		plan.maxTokens = limit.(int)
	}
	replays := map[string]int{}
	for attempt := 1; ; attempt++ {
		wire, beta, applied := applySendPlan(body, plan)
		if applied.maxTokens > 0 && attempt == 1 {
			log.Info("anthropic: max_tokens lowered to the model's output limit learned from Anthropic",
				"receipt", true, "decision", "max_tokens_clamped", "model_id", model, "max_tokens_sent", applied.maxTokens)
		}
		logRequestDispatch(log.With("attempt", attempt), req, wire, append(seam.CloneRequestAdjustments(encoded), recoveryAdjustments(body, wire, applied)...))
		trace := &sendTrace{}
		effect := beforeEffect
		if attempt > 1 {
			effect = nil // this attempt's effect boundary is already recorded
		}
		resp, err := a.transport.send(ctx, wire, cred, effect, beta, trace)
		if err != nil {
			return sendResult{err: err, wire: wire, trace: trace, applied: applied}
		}
		mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mediaErr != nil || len(mediaType) > 128 {
			mediaType = "unavailable"
		}
		log.Info("anthropic: response received", "receipt", true, "status", resp.StatusCode, "attempt", attempt,
			"requested_stream", req.Command.Stream, "response_media_type", mediaType,
			"thinking_drop_block", applied.dropBlock, "thinking_stripped", applied.strip,
			"thinking_blocks_stripped", applied.stripped)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return sendResult{resp: resp, wire: wire, trace: trace, applied: applied}
		}
		ev, perr := captureNon2xx(resp)
		_, canDropBlock := withDropBlock(wire)
		next, decision, kind := nextSendPlan(applied, resp.StatusCode, perr, req.Binding, canDropBlock)
		if decision == "" || replays[kind] >= replayBudget[kind] {
			if decision != "" {
				log.Warn("anthropic: documented recovery already used for this request; not replaying",
					"decision", "recovery_budget_exhausted", "next_recovery", decision, "attempt", attempt,
					"rejected_request_id", ev.ProviderRequestID, "account_id", account, "model_id", model)
			}
			return sendResult{ev: ev, perr: perr, wire: wire, trace: trace, applied: applied}
		}
		replays[kind]++
		log.Info("anthropic: request rejected; replaying with the documented recovery",
			"receipt", true, "decision", decision, "attempt", attempt, "status", resp.StatusCode,
			"rejected_request_id", ev.ProviderRequestID, "account_id", account, "model_id", model)
		plan = next
	}
}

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
