package appserver

import "encoding/json"

// Ported from the earlier implementation's appserver event params.
// Event payloads stay transport-only; union-shaped item bodies are kept raw so
// a vendor addition does not make an unrelated notification undecodable.

type TokenUsageParams struct {
	ThreadID   string           `json:"threadId"`
	TurnID     string           `json:"turnId"`
	TokenUsage ThreadTokenUsage `json:"tokenUsage"`
}

type ThreadTokenUsage struct {
	Last               TokenUsageBreakdown `json:"last"`
	Total              TokenUsageBreakdown `json:"total"`
	ModelContextWindow *int64              `json:"modelContextWindow"`
}

type TokenUsageBreakdown struct {
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
	TotalTokens           int64 `json:"totalTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
}

type AgentMessageDeltaParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

type ReasoningTextDeltaParams struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	ContentIndex int    `json:"contentIndex"`
	Delta        string `json:"delta"`
}

type ReasoningSummaryTextDeltaParams struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	SummaryIndex int    `json:"summaryIndex"`
	Delta        string `json:"delta"`
}

type ItemStartedParams struct {
	ThreadID    string          `json:"threadId"`
	TurnID      string          `json:"turnId"`
	StartedAtMs int64           `json:"startedAtMs"`
	Item        json.RawMessage `json:"item"`
}

type ItemCompletedParams struct {
	ThreadID      string          `json:"threadId"`
	TurnID        string          `json:"turnId"`
	CompletedAtMs int64           `json:"completedAtMs"`
	Item          json.RawMessage `json:"item"`
}

type MCPToolCallProgressParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Message  string `json:"message"`
}

type ItemKind struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

const (
	ItemTypeAgentMessage      = "agentMessage"
	ItemTypeReasoning         = "reasoning"
	ItemTypeUserMessage       = "userMessage"
	ItemTypeContextCompaction = "contextCompaction"
	ItemTypeMCPToolCall       = "mcpToolCall"
)

const (
	TurnStatusInProgress  = "inProgress"
	TurnStatusCompleted   = "completed"
	TurnStatusInterrupted = "interrupted"
	TurnStatusFailed      = "failed"
)
