package compatinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const probeChatTimeout = 60 * time.Second

type chatAttempt struct {
	Status   int
	Rejected string // lowercased, bounded 4xx body; read only to see which parameter was named
	Stream   streamObservation
	Err      error
}

func probeBody(model, limitParam string) []byte {
	body := map[string]any{
		"model":          model,
		"messages":       []map[string]string{{"role": "user", "content": "Reply with the single word ok"}},
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
		"tools": []map[string]any{{"type": "function", "function": map[string]any{
			"name": "noop", "description": "Does nothing.",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{}}}}},
		limitParam: 64,
	}
	raw, _ := json.Marshal(body)
	return raw
}

func chatOnce(ctx context.Context, client *http.Client, base, model, limitParam string, cred seam.HTTPCredentialHandle) chatAttempt {
	ctx, cancel := context.WithTimeout(ctx, probeChatTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(probeBody(model, limitParam)))
	if err != nil {
		return chatAttempt{Err: typed(CauseUnavailable, 0)}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if err := applyCred(req, cred); err != nil {
		return chatAttempt{Err: err}
	}
	safe := *client
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := safe.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return chatAttempt{Err: ctx.Err()}
		}
		return chatAttempt{Err: typed(CauseUnavailable, 0)}
	}
	defer resp.Body.Close()
	out := chatAttempt{Status: resp.StatusCode}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		out.Stream = observeStream(resp.Body)
		return out
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	out.Rejected = strings.ToLower(string(raw))
	return out
}

// chatObservation is the chat step outcome: observed dialect fields and, when
// the step failed, its typed error.
type chatObservation struct {
	Dialect compatdialect.Dialect
	Err     error
}

// probeChat sends the tiny streamed chat, retrying once with max_tokens when
// the host names max_completion_tokens as the problem. Both attempts are logged.
func probeChat(ctx context.Context, client *http.Client, settings providerconfig.CompatSettings, model string,
	cred seam.HTTPCredentialHandle) chatObservation {
	host := hostOf(settings.BaseURL)
	param := compatdialect.MaxCompletionTokens
	var final chatAttempt
	for attempt := 1; attempt <= 2; attempt++ {
		started := time.Now()
		final = chatOnce(ctx, client, settings.BaseURL, model, param, cred)
		slog.Info("compat probe chat attempt", "module", "provider.compatinfo", "host", host, "model", model,
			"step", "chat_stream", "attempt", attempt, "token_limit_param", param, "status", final.Status,
			"cause", Cause(final.Err), "duration_ms", time.Since(started).Milliseconds())
		if attempt == 1 && final.Err == nil && final.Status == http.StatusBadRequest &&
			strings.Contains(final.Rejected, compatdialect.MaxCompletionTokens) {
			param = compatdialect.MaxTokens
			continue
		}
		break
	}
	var obs chatObservation
	switch {
	case final.Err != nil:
		obs.Err = final.Err
	case final.Status >= 200 && final.Status < 300:
		if final.Stream.Chunks == 0 {
			obs.Err = typed("stream_invalid", final.Status)
			return obs
		}
		obs.Dialect.TokenLimitParam = compatdialect.Observe(param)
		obs.Dialect.ToolCalling = compatdialect.Observe(compatdialect.Supported)
		obs.Dialect.StreamUsage = final.Stream.usageField()
		obs.Dialect.ReasoningField = final.Stream.reasoningField()
	case (final.Status == http.StatusBadRequest || final.Status == http.StatusNotFound) && strings.Contains(final.Rejected, "tool"):
		obs.Dialect.ToolCalling = compatdialect.Observe(compatdialect.Unsupported)
		obs.Err = typed("tools_unsupported", final.Status)
	default:
		obs.Err = statusError(final.Status)
	}
	return obs
}
