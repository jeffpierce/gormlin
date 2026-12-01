package palacecontext

import (
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cut names are "<section>:<database>:<id>": the section is whiff, recent,
// project, sessions, about, shared, previous_handoff or handoff.
const (
	cutWhiff           = "whiff"
	cutPreviousHandoff = "previous_handoff"
	cutHandoff         = "handoff"
	// cutCause is the only reason boundedJSON cuts anything.
	cutCause = "context_json_over_16KiB"
)

// envelopeReport is what the prepared line says about the rendered context:
// its size, whether the handoff reached the model, and each record cut.
type envelopeReport struct {
	bytes       int
	handoffSent bool
	handoffID   int64
	cuts        []string
}

func reportEnvelope(text string, rendered contextEnvelope) envelopeReport {
	report := envelopeReport{bytes: len(text), cuts: rendered.cuts}
	if text != "" && rendered.Bootstrap != nil && rendered.Bootstrap.Handoff != nil {
		report.handoffSent, report.handoffID = true, rendered.Bootstrap.Handoff.ID
	}
	return report
}

// attrs are the prepared/degraded line's keys for the envelope.
func (r envelopeReport) attrs() []any {
	attrs := []any{"context_bytes", r.bytes, "handoff_sent", r.handoffSent, "envelope_cut_count", len(r.cuts)}
	if r.handoffSent {
		attrs = append(attrs, "handoff_id", r.handoffID)
	}
	if len(r.cuts) > 0 {
		attrs = append(attrs, "envelope_cut", strings.Join(r.cuts, ","), "envelope_cut_cause", cutCause)
	}
	return attrs
}

// logCuts gives a cut handoff its own ERROR line (jeff:215: 'Error: This shit
// broke'): the session's continuity broke. Every other cut - a whiff, a
// bootstrap stub, the previous handoff's stub - happened and is named at INFO
// on the prepared line (attrs); on the snapshot of 2026-12-01 12:46 the prime
// bootstrap alone is ~25 KB, so stubs are cut on every session start and a
// WARN there would page on every start with nothing about to break.
func (r envelopeReport) logCuts(log *slog.Logger, req seam.PalaceTurnContextRequest) {
	for _, cut := range r.cuts {
		if strings.HasPrefix(cut, cutHandoff+":") {
			log.Error("palace automatic context cut the handoff", "module", "palace", "config_revision", req.ConfigRevision,
				"conversation_id", req.ConversationID, "cause_type", cutCause, "handoff_cut", cut,
				"context_bytes", r.bytes, "envelope_cut", strings.Join(r.cuts, ","))
		}
	}
}
