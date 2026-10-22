package codex

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

// The app-server wire vocabulary this adapter speaks, per doc.go and
// wire-contract.v1.md's "OpenAI Codex subscription app-server" section. The
// pinned reference omits a jsonrpc field and the installed schema is
// unproven (doc.go:9-10), so every payload here is decoded defensively: a
// shape mismatch is ERR-PROTOCOL-UNQUALIFIED evidence, never a guess and
// never silently dropped.

// Request/notification method names this adapter sends or expects.
const (
	methodInitialize           = "initialize"
	notifyInitialized          = "initialized"
	methodThreadStart          = "thread/start"
	methodThreadResume         = "thread/resume"
	methodThreadSettingsUpdate = "thread/settings/update"
	methodTurnStart            = "turn/start"
	methodTurnInterrupt        = "turn/interrupt"

	notifyTurnStarted        = "turn/started"
	notifyItemStarted        = "item/started"
	notifyItemCompleted      = "item/completed"
	notifyMCPToolProgress    = "item/mcpToolCall/progress"
	notifyCommandOutputDelta = "item/commandExecution/outputDelta"
	notifyAgentMessageDelta  = "item/agentMessage/delta"
	notifyTokenUsage         = "turn/tokenUsage"
	notifyTurnCompleted      = "turn/completed"
	notifyError              = "error" // v2 ErrorNotification
)

// Item types the wire contract requires this adapter to observe and report,
// never re-execute. The installed app-server uses camelCase ThreadItem
// discriminators; the snake_case values are accepted only by the explicit
// edge normalizer in native_projection.go for older observed payloads.
const (
	itemTypeCommandExecution  = "commandExecution"
	itemTypeMCPToolCall       = "mcpToolCall"
	itemTypeContextCompaction = "contextCompaction"
	legacyCommandExecution    = "command_execution"
	legacyMCPToolCall         = "mcp_tool_call"
)

// threadStartParams is turn/start's sibling: an empty body for a fresh
// thread/start call. thread/resume carries the prior thread id instead.
type threadStartParams struct{}

type threadResumeParams struct {
	ThreadID string `json:"threadId"`
}

type threadStartResult struct {
	ThreadID string `json:"threadId"`
}

// turnStartParams is the turn/start request body: explicit threadId, input,
// and model, per doc.go:6-8. Effort is optional and comes from the host's
// General thinking default when configured.
type turnStartParams struct {
	ThreadID string                `json:"threadId"`
	Input    []appserver.UserInput `json:"input"`
	Model    string                `json:"model"`
	Effort   string                `json:"effort,omitempty"`
	Cwd      string                `json:"cwd,omitempty"`
}

type turnStartResult struct {
	TurnID string `json:"turnId"`
}

type turnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// turnStartedParams is turn/started's notification body.
type turnStartedParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

type itemNotificationParams struct {
	ThreadID string          `json:"threadId"`
	TurnID   string          `json:"turnId"`
	Item     json.RawMessage `json:"item"`
}

type nativeToolProgressParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Message  string `json:"message"`
	Delta    string `json:"delta"`
}

// agentMessageDeltaParams is item/agentMessage/delta's body: incremental
// assistant text keyed to the item that is accumulating it.
type agentMessageDeltaParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

// tokenCount is one usage snapshot. cached_input_tokens is a subset of
// input_tokens (already-cached context the provider re-read, not additional
// spend), which is exactly why usageFromTokenInfo subtracts it rather than
// reporting input_tokens as-is.
type tokenCount struct {
	InputTokens           *int64 `json:"input_tokens"`
	CachedInputTokens     *int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens *int64 `json:"cache_write_input_tokens"`
	OutputTokens          *int64 `json:"output_tokens"`
	ReasoningOutputTokens *int64 `json:"reasoning_output_tokens"`
	TotalTokens           *int64 `json:"total_tokens"`
}

// tokenUsageInfo carries both a running Total and the Last snapshot. The
// legacy receipt shape below retains Last for compatibility, while the
// durable usage observer receives both counters and computes thread deltas.
type tokenUsageInfo struct {
	Total              *tokenCount `json:"total_token_usage"`
	Last               *tokenCount `json:"last_token_usage"`
	ModelContextWindow *int64      `json:"model_context_window"`
}

type tokenUsageParams struct {
	ThreadID       string         `json:"threadId"`
	TurnID         string         `json:"turnId"`
	Info           tokenUsageInfo `json:"info"`
	ObservedMethod string         `json:"_observed_method,omitempty"`
}

type turnCompletedParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// usageFacts is the redacted shape marshalled into seam.Usage.Facts. Field
// names are this adapter's own choice (receipt.go:69-74 defers the usage
// fact schema to each provider), not a frozen contract shape.
type usageFacts struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	UncachedInputTokens   int64 `json:"uncached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

// decodeNotification unmarshals raw into out, turning any shape mismatch
// into an explicit error instead of a partially-populated zero value: the
// installed schema is unproven (doc.go:9), so a decode failure here is
// exactly the ERR-PROTOCOL-UNQUALIFIED evidence the caller must attach.
func decodeNotification[T any](raw json.RawMessage, out *T) error {
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("payload does not match the expected shape: %w", err)
	}
	return nil
}

// usageFromTokenInfo builds the legacy seam.Usage compatibility facts from
// Last, with cached input subtracted out of the reported input count. It
// returns an error when Last is absent: a usage notification with no
// last_token_usage is itself a schema mismatch this adapter does not guess.
func usageFromTokenInfo(info tokenUsageInfo) (usageFacts, error) {
	if info.Last == nil {
		return usageFacts{}, fmt.Errorf("token usage notification carries no last_token_usage")
	}
	if info.Last.InputTokens == nil || info.Last.CachedInputTokens == nil || info.Last.OutputTokens == nil || info.Last.ReasoningOutputTokens == nil || info.Last.TotalTokens == nil {
		return usageFacts{}, fmt.Errorf("token usage notification has incomplete last_token_usage")
	}
	uncached := *info.Last.InputTokens - *info.Last.CachedInputTokens
	if uncached < 0 {
		uncached = 0
	}
	cacheWrite := int64(0)
	if info.Last.CacheWriteInputTokens != nil {
		cacheWrite = *info.Last.CacheWriteInputTokens
	}
	return usageFacts{
		InputTokens:           *info.Last.InputTokens,
		CachedInputTokens:     *info.Last.CachedInputTokens,
		CacheWriteInputTokens: cacheWrite,
		UncachedInputTokens:   uncached,
		OutputTokens:          *info.Last.OutputTokens,
		ReasoningOutputTokens: *info.Last.ReasoningOutputTokens,
		TotalTokens:           *info.Last.TotalTokens,
	}, nil
}
