package codex

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func continuationObservationFailure(reason string) *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseProvider,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: "Gormlin could not match the saved provider turn to this conversation. Check the conversation before sending again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.continuation", Type: reason}}
}

func (a *Adapter) inspectTip(ctx context.Context, raw json.RawMessage, turnsIncluded bool) seam.RemoteContinuation {
	var result threadReadResult
	if json.Unmarshal(raw, &result) != nil {
		return seam.RemoteContinuation{Failure: "thread_history_unqualified"}
	}
	r := seam.RemoteContinuation{ThreadID: result.Thread.ID, ThreadStatus: result.Thread.Status.Type, HistoryMode: result.Thread.HistoryMode, TipMethod: "embedded_legacy_turns"}
	if r.HistoryMode == "" {
		r.HistoryMode = "legacy"
	}
	if r.ThreadID == "" {
		r.Failure = "thread_identity_missing"
		return r
	}
	if r.HistoryMode == "paginated" {
		r.TipMethod = "thread/turns/list:desc:1"
		page, err := a.transport.Do(ctx, "thread/turns/list", map[string]any{
			"threadId": r.ThreadID, "sortDirection": "desc", "limit": 1, "itemsView": "notLoaded",
		})
		if err != nil {
			r.Failure = "latest_turn_read_failed"
			return r
		}
		return qualifyLatestTurn(r, page)
	}
	if r.HistoryMode != "legacy" {
		r.Failure = "thread_history_mode_unqualified"
		return r
	}
	// Only a legacy thread needs its turns for the last one. Hydrating a
	// paginated thread in full is deprecated by Codex and costs every resume a
	// read of the whole history, so thread/read callers omit turns.
	if !turnsIncluded {
		full, err := a.transport.Do(ctx, "thread/read", map[string]any{"threadId": r.ThreadID, "includeTurns": true})
		if err != nil {
			r.Failure = "thread_read_failed"
			return r
		}
		result = threadReadResult{}
		if json.Unmarshal(full, &result) != nil {
			r.Failure = "thread_history_unqualified"
			return r
		}
		if result.Thread.ID != r.ThreadID || (result.Thread.HistoryMode != "" && result.Thread.HistoryMode != "legacy") {
			r.Failure = "thread_history_identity_changed"
			return r
		}
		r.ThreadStatus = result.Thread.Status.Type
	}
	r.Complete = true
	if n := len(result.Thread.Turns); n > 0 {
		r.TurnID, r.TurnStatus = result.Thread.Turns[n-1].ID, result.Thread.Turns[n-1].Status
		r.TurnCompletedAt = result.Thread.Turns[n-1].CompletedAt
	}
	return r
}

func qualifyLatestTurn(r seam.RemoteContinuation, raw json.RawMessage) seam.RemoteContinuation {
	var page struct {
		Data *[]struct {
			ID          string `json:"id"`
			Status      string `json:"status"`
			CompletedAt *int64 `json:"completedAt"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Data == nil || len(*page.Data) > 1 {
		r.Failure = "latest_turn_page_unqualified"
		return r
	}
	if len(*page.Data) == 0 {
		r.Failure = "latest_turn_missing"
		return r
	}
	turn := (*page.Data)[0]
	if turn.ID == "" || turn.Status == "" {
		r.Failure = "latest_turn_identity_unqualified"
		return r
	}
	r.TurnID, r.TurnStatus, r.Complete = turn.ID, turn.Status, true
	r.TurnCompletedAt = turn.CompletedAt
	return r
}
