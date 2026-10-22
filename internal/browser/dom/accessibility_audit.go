package dom

import "github.com/jeffpierce/gormlin/internal/seam"

// Axe findings are page-derived observations. They never carry tool authority.
type AxeNode struct {
	HTML           string   `json:"html"`
	Target         []string `json:"target"`
	FailureSummary string   `json:"failure_summary"`
}

type AxeFinding struct {
	ID          string    `json:"id"`
	Impact      string    `json:"impact"`
	Description string    `json:"description"`
	Help        string    `json:"help"`
	HelpURL     string    `json:"help_url"`
	Nodes       []AxeNode `json:"nodes"`
	NodeCount   int       `json:"node_count"`
}

type AxeAuditRead struct {
	Context          seam.BrowserReadContext `json:"execution_context"`
	URL              string                  `json:"url"`
	Title            string                  `json:"title"`
	ObservedAt       string                  `json:"observed_at"`
	AxeVersion       string                  `json:"axe_version"`
	Violations       []AxeFinding            `json:"violations"`
	Incomplete       []AxeFinding            `json:"incomplete"`
	ViolationCount   int                     `json:"violation_count"`
	IncompleteCount  int                     `json:"incomplete_count"`
	Truncated        bool                    `json:"truncated"`
	TabID            string                  `json:"tab_id"`
	TargetID         string                  `json:"target_id"`
	Generation       uint64                  `json:"generation"`
	Revision         uint64                  `json:"revision"`
	StartRevision    uint64                  `json:"start_revision"`
	DocumentRevision uint64                  `json:"document_revision"`
}
