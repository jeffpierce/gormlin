package seam

type UsageSessionBudgetCoverage string

const (
	UsageSessionBudgetComplete         UsageSessionBudgetCoverage = "complete"
	UsageSessionBudgetPartial          UsageSessionBudgetCoverage = "partial"
	UsageSessionBudgetEstimated        UsageSessionBudgetCoverage = "estimated"
	UsageSessionBudgetPartialEstimated UsageSessionBudgetCoverage = "partial_estimated"
	UsageSessionBudgetUnavailable      UsageSessionBudgetCoverage = "unavailable"
)

// UsageSessionBudget projects finalized accounting, never later mutable native
// observations. Tokens is the known observed-plus-estimated subtotal, not proof
// of complete consumption. Nil subtotals mean no counters of that class; a
// pointer to zero means recorded zero. Percent is nil with no known counters or
// budget off; otherwise Coverage qualifies the whole, rounded-down percentage.
// Complete/estimated require complete replay and counter coverage. Partial
// standing below a threshold cannot establish that usage is within budget.
type UsageSessionBudget struct {
	ConversationID    OpaqueID                   `json:"conversation_id"`
	Tokens            int64                      `json:"tokens"`
	Percent           *int                       `json:"percent"`
	ObservedTokens    *int64                     `json:"observed_tokens"`
	EstimatedTokens   *int64                     `json:"estimated_tokens"`
	CountedRequests   int                        `json:"counted_requests"`
	InputGapRequests  int                        `json:"input_gap_requests"`
	OutputGapRequests int                        `json:"output_gap_requests"`
	Coverage          UsageSessionBudgetCoverage `json:"coverage"`
}

// UsageSessionReplayCoverage qualifies all-time session standing separately
// from the history graph's date range. Unattributable gaps cannot become invented
// per-conversation missing-counter counts. ConversationLimitReached also means
// an absent row cannot safely be described as having no recorded usage.
type UsageSessionReplayCoverage struct {
	Complete                 bool `json:"complete"`
	ReplayMonths             int  `json:"replay_months"`
	OmittedMonthFiles        int  `json:"omitted_month_files"`
	UnreadableFiles          int  `json:"unreadable_files"`
	UnreadableLines          int  `json:"unreadable_lines"`
	ListingFailed            bool `json:"listing_failed"`
	ConversationLimitReached bool `json:"conversation_limit_reached"`
}
