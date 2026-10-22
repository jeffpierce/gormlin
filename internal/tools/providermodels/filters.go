package providermodels

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type modelView struct {
	ID                string                  `json:"id"`
	DisplayName       string                  `json:"display_name,omitempty"`
	Line              string                  `json:"line,omitempty"`
	Lifecycle         string                  `json:"lifecycle,omitempty"`
	Capabilities      *seam.ModelCapabilities `json:"capabilities,omitempty"`
	Methods           []string                `json:"methods,omitempty"`
	ReleasedAt        *time.Time              `json:"released_at,omitempty"`
	CreatedAt         *time.Time              `json:"created_at,omitempty"`
	InputTokenLimit   *int64                  `json:"input_token_limit,omitempty"`
	OutputTokenLimit  *int64                  `json:"output_token_limit,omitempty"`
	Digest            string                  `json:"digest,omitempty"`
	RemoteModel       string                  `json:"remote_model,omitempty"`
	RemoteHost        string                  `json:"remote_host,omitempty"`
	UnavailableReason string                  `json:"unavailable_reason,omitempty"`
	RouteModelChoices []routeModelChoice      `json:"route_model_choices,omitempty"`
}

type listOptions struct {
	Account, Route, Vendor, Model, Purpose, PurposeUnknownMatch string
	Offset, Limit                                               int
	FullDetail                                                  bool
}

type modelRow struct {
	accountIndex int
	routeID      string
	model        modelView
}

const defaultPageSize = 20
const maxPageSize = 100

func textMatch(value, filter string) bool {
	return filter == "" || strings.Contains(strings.ToLower(value), strings.ToLower(filter))
}

// Purpose uses provider-reported methods or known capabilities only. A nil
// support bit is unknown, so callers can explicitly choose include or exclude.
func purposeMatch(model modelView, purpose string) (known, matches bool) {
	if purpose == "" {
		return false, true
	}
	for _, method := range model.Methods {
		if strings.EqualFold(method, purpose) || strings.Contains(strings.ToLower(method), strings.ToLower(purpose)) {
			return true, true
		}
	}
	if model.Capabilities == nil {
		return false, false
	}
	var capability *bool
	switch strings.ToLower(purpose) {
	case "effort", "reasoning", "reasoning effort":
		if model.Capabilities.Effort != nil {
			capability = model.Capabilities.Effort.Supported
		}
	case "thinking":
		if model.Capabilities.Thinking != nil {
			capability = model.Capabilities.Thinking.Supported
		}
	}
	if capability == nil {
		return false, false
	}
	return true, *capability
}
