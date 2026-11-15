package compatinfo

import (
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProbeStep is one thing the probe tried. Cause is empty when OK.
type ProbeStep struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	Cause      string `json:"cause,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// FieldChange is one dialect field the probe observed, beside what the record
// held before. Disagreement is true when a known previous value differs, so the
// caller can log a declared-versus-observed conflict.
type FieldChange struct {
	Name         string              `json:"name"`
	Previous     compatdialect.Field `json:"previous"`
	New          compatdialect.Field `json:"new"`
	Disagreement bool                `json:"disagreement"`
}

// ProbeResult. Dialect holds observed fields only (the rest stay Unknown);
// Merged is settings.Dialect.MergeObserved(Dialect).
type ProbeResult struct {
	Host           string                    `json:"host"`
	Model          string                    `json:"model"`
	Dialect        compatdialect.Dialect     `json:"dialect"`
	Merged         compatdialect.Dialect     `json:"merged"`
	Changes        []FieldChange             `json:"changes,omitempty"`
	Steps          []ProbeStep               `json:"steps"`
	Attempts       []seam.CompatProbeAttempt `json:"attempts"`
	StepsSucceeded bool                      `json:"steps_succeeded"`
	ModelCount     int                       `json:"model_count"`
}

func buildChanges(previous, observed compatdialect.Dialect) []FieldChange {
	var out []FieldChange
	old := previous.Normalize().Fields()
	for i, nf := range observed.Fields() {
		if nf.Field.State != compatdialect.Observed {
			continue
		}
		prev := old[i].Field
		if prev == nf.Field {
			continue
		}
		out = append(out, FieldChange{Name: nf.Name, Previous: prev, New: nf.Field,
			Disagreement: prev.Known() && prev.Value != nf.Field.Value})
	}
	return out
}
