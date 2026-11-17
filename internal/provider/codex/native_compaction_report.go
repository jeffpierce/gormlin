package codex

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostCompactionReport is what Codex said during a compaction the host
// requested (thread/compact/start): the turn it ran in, its own count of the
// compacted context, and its error when it failed.
type hostCompactionReport struct {
	turn string
	// estimateAfter is Codex's count of the compacted history: after
	// installing a compaction Codex recomputes its token usage and reports it
	// as thread/tokenUsage/updated with no input (codex-rs session/mod.rs
	// recompute_token_usage). requestInput is the compaction request's own
	// input, when Codex reports one.
	estimateAfter, requestInput int64
	err                         codexTurnError
	errSeen                     bool
}

// observe reads one event addressed to the compaction's thread.
func (r *hostCompactionReport) observe(method, turnID string, params json.RawMessage) {
	if r == nil {
		return
	}
	switch method {
	case appserver.NotifTurnStarted, appserver.NotifItemStarted:
		if r.turn == "" && (method == appserver.NotifTurnStarted || contextCompactionStarted(params)) {
			r.turn = turnID
		}
	case appserver.NotifTokenUsage:
		var p struct {
			TokenUsage struct {
				Last struct {
					InputTokens *int64 `json:"inputTokens"`
					TotalTokens *int64 `json:"totalTokens"`
				} `json:"last"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(params, &p) != nil || p.TokenUsage.Last.TotalTokens == nil {
			return
		}
		if p.TokenUsage.Last.InputTokens == nil || *p.TokenUsage.Last.InputTokens == 0 {
			r.estimateAfter = *p.TokenUsage.Last.TotalTokens
		} else {
			r.requestInput = *p.TokenUsage.Last.InputTokens
		}
	case appserver.NotifError:
		var p struct {
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(params, &p) == nil {
			if observed, ok := decodeTurnError(p.Error); ok {
				r.err, r.errSeen = observed, true
			}
		}
	}
}

func contextCompactionStarted(params json.RawMessage) bool {
	var p struct {
		Item struct{ ID, Type string } `json:"item"`
	}
	return json.Unmarshal(params, &p) == nil && p.Item.ID != "" && p.Item.Type == appserver.ItemTypeContextCompaction
}

// failure names a failed compaction turn with Codex's own error.
func (r *hostCompactionReport) failure(status string) error {
	cause := "Codex reported no error"
	if r != nil && r.errSeen {
		cause = fmt.Sprintf("Codex error %s (HTTP %d): %s", r.err.Reason, r.err.HTTPStatus, r.err.Message)
	}
	return fmt.Errorf("codex: context compaction turn ended with status %q: %s", status, cause)
}

func (r *hostCompactionReport) logCompleted(log *slog.Logger, req seam.DispatchRequest, source seam.ProviderSession,
	observation seam.NativeContextCompactionObservation) {
	if log == nil || r == nil {
		return
	}
	after := any("not reported")
	if r.estimateAfter > 0 {
		after = r.estimateAfter
	}
	log.Info("codex: native context compaction completed", threadCompactionFor(req.ContextBudget).attrs(
		"module", "provider.codex.managed", "operation_id", string(req.Command.OperationID),
		"conversation_id", string(req.Command.ConversationID), "compacted_by", "host request (thread/compact/start)",
		"thread_id", source.ProviderSessionID, "source_turn_id", source.ProviderTurnID,
		"compaction_turn_id", observation.Session.ProviderTurnID, "item_id", observation.ItemID,
		"compaction_request_input_tokens", r.requestInput, "codex_estimate_after_tokens", after)...)
}

func (r *hostCompactionReport) logFailed(log *slog.Logger, req seam.DispatchRequest, source seam.ProviderSession, err error) {
	if log == nil || r == nil {
		return
	}
	log.Warn("codex: native context compaction failed", threadCompactionFor(req.ContextBudget).attrs(
		"module", "provider.codex.managed", "operation_id", string(req.Command.OperationID),
		"conversation_id", string(req.Command.ConversationID), "compacted_by", "host request (thread/compact/start)",
		"thread_id", source.ProviderSessionID, "source_turn_id", source.ProviderTurnID, "compaction_turn_id", r.turn,
		"provider_reason", r.err.Reason, "http_status", r.err.HTTPStatus, "provider_message", r.err.Message,
		"cause", err.Error(), "effect", "this request installed no compaction")...)
}
