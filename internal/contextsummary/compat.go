// Package contextsummary reads saved summary formats without restoring retained source.
package contextsummary

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	MaxSummaryBytes = 256 << 10
	LegacyMethod    = "summarize-retained-source-v1"
	legacyFormat    = "gormlin-retained-source-v1"
	Plain           = "plain"
	LegacyNarrative = "legacy_narrative"
	Unusable        = "unusable"
)

// Result has a closed status and cause. Narrative is only for provider projection,
// never for diagnostic or status output. Byte counts do not expose its contents.
type Result struct {
	Narrative      string
	Status         string
	Cause          string
	SummaryBytes   int
	NarrativeBytes int
}

func (r Result) Usable() bool { return r.Status == Plain || r.Status == LegacyNarrative }

// Read recognizes the retired method only by its explicit marker. A methodless
// or current narrative may itself be JSON and remains plain text.
func Read(method, summary string) Result {
	result := Result{Status: Unusable, SummaryBytes: len(summary)}
	if len(summary) > MaxSummaryBytes {
		result.Cause = "summary_too_large"
		return result
	}
	if strings.TrimSpace(summary) == "" {
		result.Cause = "empty_summary"
		return result
	}
	switch method {
	case "", seam.ContextSummaryMethod:
		result.Status, result.Narrative = Plain, summary
	case LegacyMethod:
		var envelope struct {
			Format    string `json:"format"`
			Narrative string `json:"narrative"`
		}
		if err := json.Unmarshal([]byte(summary), &envelope); err != nil {
			result.Cause = "invalid_envelope"
			return result
		}
		if envelope.Format != legacyFormat {
			result.Cause = "unsupported_format"
			return result
		}
		if strings.TrimSpace(envelope.Narrative) == "" {
			result.Cause = "empty_narrative"
			return result
		}
		if len(envelope.Narrative) > MaxSummaryBytes {
			result.Cause = "narrative_too_large"
			return result
		}
		result.Status, result.Narrative = LegacyNarrative, envelope.Narrative
	default:
		result.Cause = "unsupported_method"
		return result
	}
	result.NarrativeBytes = len(result.Narrative)
	return result
}
