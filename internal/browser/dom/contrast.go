package dom

import "github.com/jeffpierce/gormlin/internal/seam"

type ContrastRead struct {
	Context          seam.BrowserReadContext `json:"execution_context"`
	URL              string                  `json:"url"`
	Title            string                  `json:"title"`
	ObservedAt       string                  `json:"observed_at"`
	Selector         string                  `json:"selector"`
	Status           string                  `json:"status"`
	Reason           string                  `json:"reason,omitempty"`
	Foreground       string                  `json:"observed_foreground"`
	Background       string                  `json:"observed_background"`
	Ratio            *float64                `json:"ratio,omitempty"`
	BackgroundSource string                  `json:"background_source,omitempty"`
	TabID            string                  `json:"tab_id"`
	TargetID         string                  `json:"target_id"`
	Generation       uint64                  `json:"generation"`
	Revision         uint64                  `json:"revision"`
	StartRevision    uint64                  `json:"start_revision"`
	DocumentRevision uint64                  `json:"document_revision"`
}
