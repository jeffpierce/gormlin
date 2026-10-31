package seam

import (
	"context"
	"time"
)

// SchemaUsageHistory is the query for the daily usage graphs and the
// per-conversation session budget standing (DESIGN.md 9.1).
const SchemaUsageHistory = "gormlin.usage.history.v1"

// UsageHistoryRequest names the graph span in days: 30 or 90.
type UsageHistoryRequest struct {
	Days int `json:"days"`
}

// UsageHistoryDay is one local calendar day of provider requests. Cost holds
// the summed estimated cost per currency; a request the pricing authority could
// not value contributes tokens only.
type UsageHistoryDay struct {
	Date         string            `json:"date"`
	Requests     int               `json:"requests"`
	InputTokens  int64             `json:"input_tokens"`
	OutputTokens int64             `json:"output_tokens"`
	Cost         map[string]string `json:"cost"`
}

// UsageSessionBudget is one conversation's running token total against the
// session budget. Percent is whole percent of the budget used, 0 when the
// budget is off.
type UsageSessionBudget struct {
	ConversationID OpaqueID `json:"conversation_id"`
	Tokens         int64    `json:"tokens"`
	Percent        int      `json:"percent"`
}

// UsageHistoryReply is the graph series and the budget standing, both computed
// in memory from the usage log.
type UsageHistoryReply struct {
	AsOf       time.Time         `json:"as_of"`
	Days       int               `json:"days"`
	From       string            `json:"from"`
	To         string            `json:"to"`
	Timezone   string            `json:"timezone"`
	Points     []UsageHistoryDay `json:"points"`
	Currencies []string          `json:"currencies"`
	Requests   int               `json:"requests"`
	Unpriced   int               `json:"unpriced_requests"`
	// BudgetTokens is the per-conversation token budget; 0 means off.
	BudgetTokens int64 `json:"budget_tokens"`
	// Sessions lists the conversations with the most tokens, at most SessionsShown.
	Sessions      []UsageSessionBudget `json:"sessions"`
	SessionsTotal int                  `json:"sessions_total"`
}

// UsageHistorySessionsShown bounds Sessions.
const UsageHistorySessionsShown = 50

type UsageHistoryReader interface {
	UsageHistory(ctx context.Context, request UsageHistoryRequest) (UsageHistoryReply, error)
}
