package seam

import (
	"context"
	"time"
)

// SchemaUsageHistory is the query for the daily usage graphs and the
// per-conversation session budget standing.
const SchemaUsageHistory = "gormlin.usage.history.v1"

// UsageHistoryRequest names the graph span in days: 30 or 90.
type UsageHistoryRequest struct {
	Days int `json:"days"`
}

// UsageHistoryDay preserves observed subtotals and cost evidence by currency.
// CostCoverage distinguishes complete, partial, unpriced, unknown, other-currency,
// not-applicable and known-empty days.
type UsageHistoryDay struct {
	Date                   string            `json:"date"`
	Requests               int               `json:"requests"`
	InputTokens            int64             `json:"input_tokens"`
	OutputTokens           int64             `json:"output_tokens"`
	Cost                   map[string]string `json:"cost"`
	CostCoverage           map[string]string `json:"cost_coverage"`
	MissingInput           int               `json:"missing_input_requests"`
	MissingOutput          int               `json:"missing_output_requests"`
	PartialCost            int               `json:"partial_cost_requests"`
	UnpricedCost           int               `json:"unpriced_cost_requests"`
	UnknownCurrencyCost    int               `json:"unknown_currency_cost_requests"`
	CostNotApplicable      int               `json:"cost_not_applicable_requests"`
	PartialCostByCurrency  map[string]int    `json:"partial_cost_by_currency"`
	UnpricedCostByCurrency map[string]int    `json:"unpriced_cost_by_currency"`
	CoverageComplete       bool              `json:"coverage_complete"`
	// UnpricedReasons says what the day's cost leaves out, as codes.
	UnpricedReasons []string `json:"unpriced_reasons,omitempty"`
}

// UsageHistoryReply is the graph series and the budget standing, both computed
// in memory from the usage log.
type UsageHistoryReply struct {
	AsOf                time.Time         `json:"as_of"`
	Days                int               `json:"days"`
	From                string            `json:"from"`
	To                  string            `json:"to"`
	Timezone            string            `json:"timezone"`
	Points              []UsageHistoryDay `json:"points"`
	Currencies          []string          `json:"currencies"`
	Requests            int               `json:"requests"`
	Unpriced            int               `json:"unpriced_requests"`
	MissingInput        int               `json:"missing_input_requests"`
	MissingOutput       int               `json:"missing_output_requests"`
	PartialCost         int               `json:"partial_cost_requests"`
	UnknownCurrencyCost int               `json:"unknown_currency_cost_requests"`
	CostNotApplicable   int               `json:"cost_not_applicable_requests"`
	UnknownDateLines    int               `json:"unknown_date_lines"`
	UnreadableLines     int               `json:"unreadable_lines"`
	UnreadableFiles     int               `json:"unreadable_files"`
	CoverageComplete    bool              `json:"coverage_complete"`
	// BudgetTokens is the per-conversation token budget; 0 means off.
	BudgetTokens int64 `json:"budget_tokens"`
	// BudgetAsOf is publication time, not a configuration commit timestamp.
	BudgetConfigRevision  string                     `json:"budget_config_revision"`
	BudgetAsOf            time.Time                  `json:"budget_as_of"`
	SessionReplayCoverage UsageSessionReplayCoverage `json:"session_replay_coverage"`
	// Sessions lists the conversations with the most tokens, at most SessionsShown.
	Sessions      []UsageSessionBudget `json:"sessions"`
	SessionsTotal int                  `json:"sessions_total"`
}

// UsageHistorySessionsShown bounds Sessions.
const UsageHistorySessionsShown = 50

type UsageHistoryReader interface {
	UsageHistory(ctx context.Context, request UsageHistoryRequest) (UsageHistoryReply, error)
}
