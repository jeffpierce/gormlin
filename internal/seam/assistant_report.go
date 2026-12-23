package seam

// AssistantReportReference selects existing canonical content for presentation.
// It is host-qualified only after a successful enclosing operation. It never
// replaces Response, WorkingTurns, provider context, or the retained stream.
// Consumers render only text/image blocks from the selected content; thinking,
// tools and inbox/control blocks remain canonical but are not the report.
type AssistantReportReference struct {
	Kind                string   `json:"kind"`
	WorkingTurnSequence *uint64  `json:"working_turn_sequence,omitempty"`
	ProviderItemIDs     []string `json:"provider_item_ids,omitempty"`
}

const (
	// Unavailable records an explicit host decision. Absence of the reference
	// means older history, whose existing readable response stays accessible.
	AssistantReportUnavailable   = "unavailable"
	AssistantReportWorkingTurn   = "working_turn"
	AssistantReportProviderItems = "provider_items"
	// AssistantReportTask marks a Jobs result whose report the host put
	// together from the worker's task_complete report and its final message.
	AssistantReportTask = "task_report"
)
