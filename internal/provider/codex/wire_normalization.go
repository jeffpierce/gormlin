package codex

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// NormalizeTurnStartParams converts the adapter's stable input list into the
// app-server's typed input union. Malformed input returns a fixed error.
func NormalizeTurnStartParams(params any) (appserver.TurnStartParams, error) {
	var in struct {
		ThreadID string                `json:"threadId"`
		Input    []appserver.UserInput `json:"input"`
		Model    string                `json:"model"`
		Effort   string                `json:"effort"`
		Cwd      string                `json:"cwd"`
	}
	if err := marshalUnmarshal(params, &in); err != nil {
		return appserver.TurnStartParams{}, errors.New("codex wire: turn/start parameters are not representable")
	}
	if len(in.Input) == 0 {
		return appserver.TurnStartParams{}, errors.New("codex wire: turn/start input is empty")
	}
	wire := appserver.TurnStartParams{ThreadID: in.ThreadID, Input: in.Input}
	if in.Model != "" {
		wire.Model = &in.Model
	}
	if in.Cwd != "" {
		wire.Cwd = &in.Cwd
	}
	if in.Effort != "" {
		wire.Effort = &in.Effort
	}
	return wire, nil
}

// NormalizeTurnStartResult converts the nested wire result to the adapter's
// stable {turnId} result shape.
func NormalizeTurnStartResult(raw json.RawMessage) (json.RawMessage, error) {
	var out appserver.TurnResult
	if err := json.Unmarshal(raw, &out); err != nil || out.Turn.ID == "" {
		return nil, errors.New("codex wire: turn/start result has no qualified turn id")
	}
	result, err := json.Marshal(map[string]string{"turnId": out.Turn.ID})
	if err != nil {
		return nil, errors.New("codex wire: turn/start result could not be normalized")
	}
	return result, nil
}

// NormalizeNotification maps app-server notifications to the adapter
// vocabulary, including the token usage method rename and payload shape.
func NormalizeNotification(method string, params json.RawMessage) (string, json.RawMessage, bool) {
	if method != appserver.NotifTokenUsage {
		return method, params, true
	}
	translated, ok := NormalizeTokenUsage(params)
	if !ok {
		return "", nil, false
	}
	return "turn/tokenUsage", translated, true
}

// NormalizeTokenUsage preserves the existing bounded token-count semantics.
func NormalizeTokenUsage(raw json.RawMessage) (json.RawMessage, bool) {
	var probe struct {
		ThreadID   string          `json:"threadId"`
		TurnID     string          `json:"turnId"`
		Info       json.RawMessage `json:"info"`
		TokenUsage json.RawMessage `json:"tokenUsage"`
		Usage      json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, false
	}
	if jsonPresent(probe.Info) {
		var inner struct {
			Total json.RawMessage `json:"total_token_usage"`
			Last  json.RawMessage `json:"last_token_usage"`
		}
		if err := json.Unmarshal(probe.Info, &inner); err == nil && jsonPresent(inner.Last) {
			return buildTokenUsage(probe.ThreadID, probe.TurnID, inner.Total, inner.Last, "")
		}
		return nil, false
	}
	src := probe.TokenUsage
	if !jsonPresent(src) {
		src = probe.Usage
	}
	if !jsonPresent(src) {
		return nil, false
	}
	var tu struct {
		TotalSnake         json.RawMessage `json:"total_token_usage"`
		LastSnake          json.RawMessage `json:"last_token_usage"`
		Total              json.RawMessage `json:"total"`
		Last               json.RawMessage `json:"last"`
		ModelContextWindow *int64          `json:"modelContextWindow"`
	}
	if err := json.Unmarshal(src, &tu); err != nil {
		return nil, false
	}
	total, last := tu.TotalSnake, tu.LastSnake
	if !jsonPresent(total) {
		total = tu.Total
	}
	if !jsonPresent(last) {
		last = tu.Last
	}
	if !jsonPresent(last) {
		return nil, false
	}
	return buildTokenUsageWithWindow(probe.ThreadID, probe.TurnID, total, last, appserver.NotifTokenUsage, tu.ModelContextWindow)
}

func buildTokenUsage(threadID, turnID string, total, last json.RawMessage, observedMethod string) (json.RawMessage, bool) {
	return buildTokenUsageWithWindow(threadID, turnID, total, last, observedMethod, nil)
}

func buildTokenUsageWithWindow(threadID, turnID string, total, last json.RawMessage, observedMethod string, window *int64) (json.RawMessage, bool) {
	normalizedLast, ok := NormalizeTokenCount(last)
	if !ok {
		return nil, false
	}
	info := map[string]json.RawMessage{"last_token_usage": normalizedLast}
	if window != nil {
		encoded, err := json.Marshal(window)
		if err != nil {
			return nil, false
		}
		info["model_context_window"] = encoded
	}
	if jsonPresent(total) {
		if normalizedTotal, ok := NormalizeTokenCount(total); ok {
			info["total_token_usage"] = normalizedTotal
		}
	}
	payload := map[string]any{"threadId": threadID, "turnId": turnID, "info": info}
	if observedMethod != "" {
		payload["_observed_method"] = observedMethod
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return out, true
}

func NormalizeTokenCount(raw json.RawMessage) (json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false
	}
	pick := func(names ...string) (json.RawMessage, bool) {
		for _, name := range names {
			if value, ok := m[name]; ok && jsonPresent(value) {
				return value, true
			}
		}
		return nil, false
	}
	out := map[string]json.RawMessage{}
	for snake, aliases := range map[string][]string{
		"input_tokens":             {"input_tokens", "inputTokens"},
		"cached_input_tokens":      {"cached_input_tokens", "cachedInputTokens"},
		"cache_write_input_tokens": {"cache_write_input_tokens", "cacheWriteInputTokens"},
		"output_tokens":            {"output_tokens", "outputTokens"},
		"reasoning_output_tokens":  {"reasoning_output_tokens", "reasoningOutputTokens"},
		"total_tokens":             {"total_tokens", "totalTokens"},
	} {
		if value, ok := pick(aliases...); ok {
			out[snake] = value
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, false
	}
	return encoded, true
}

func jsonPresent(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func marshalUnmarshal(params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// BoundedRPCError preserves an already-redacted seam error and replaces all
// arbitrary provider error text with a fixed diagnostic.
func BoundedRPCError(err error) error {
	if err == nil {
		return nil
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return &typed
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil {
		copy := *typedPtr
		return &copy
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errors.New("codex RPC failed")

}
