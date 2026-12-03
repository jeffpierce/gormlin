package palacecontext

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cut names are "<section>:<database>:<id>": the section is
// previous_turn_whiff (previous_turn_envelope.go), whiff, recent,
// previous_turn_whiff_status:<status> names the previous query's status cut,
// project, sessions, about, shared, previous_handoff or handoff. A role's
// dedupe notice is "dedupe_notice:<database>:<arm>".
const (
	cutWhiff           = "whiff"
	cutPreviousHandoff = "previous_handoff"
	cutHandoff         = "handoff"
	cutDedupeNotice    = "dedupe_notice"
)

// cutCauseFor is the only reason boundedJSON cuts anything: the JSON was over
// this turn's bound (context_json_over_16KiB, or _26KiB on a first turn). A
// bound less the caller's reserve still names the turn's KiB bound (rounded
// up); the reserve is its own key (context_reserved_bytes).
func cutCauseFor(limit int) string {
	return "context_json_over_" + strconv.Itoa((limit+1023)>>10) + "KiB"
}

// envelopeReport is what the prepared line says about the rendered context:
// its size, whether the handoff reached the model, and each record cut.
type envelopeReport struct {
	bytes       int
	limit       int
	handoffSent bool
	handoffID   int64
	cuts        []string
	deduped     []string
	// previousCuts are previous-turn whiffs over their own byte budget.
	previousCuts []string
	reserved     int // bytes the caller appends after the context (rollover marker)
}

func reportEnvelope(text string, rendered contextEnvelope) envelopeReport {
	report := envelopeReport{bytes: len(text), limit: rendered.bound(), cuts: rendered.cuts, deduped: rendered.deduped,
		previousCuts: rendered.previousCuts}
	if text != "" && rendered.Bootstrap != nil && rendered.Bootstrap.Handoff != nil {
		report.handoffSent, report.handoffID = true, rendered.Bootstrap.Handoff.ID
	}
	return report
}

// attrs are the prepared/degraded line's keys for the envelope.
func (r envelopeReport) attrs() []any {
	attrs := []any{"context_bytes", r.bytes, "context_limit_bytes", r.limit, "handoff_sent", r.handoffSent, "envelope_cut_count", len(r.cuts)}
	if r.handoffSent {
		attrs = append(attrs, "handoff_id", r.handoffID)
	}
	if r.reserved > 0 {
		attrs = append(attrs, "context_reserved_bytes", r.reserved)
	}
	if len(r.cuts) > 0 {
		attrs = append(attrs, "envelope_cut", strings.Join(r.cuts, ","), "envelope_cut_cause", cutCauseFor(r.limit))
	}
	if len(r.deduped) > 0 {
		attrs = append(attrs, "stubs_deduped", strings.Join(r.deduped, ","))
	}
	if len(r.previousCuts) > 0 {
		attrs = append(attrs, "previous_turn_whiffs_cut", strings.Join(r.previousCuts, ","), "previous_turn_whiffs_cut_cause", previousTurnCutCause())
	}
	return attrs
}

// logCuts gives a cut handoff its own ERROR line (jeff:215: 'Error: This shit
// broke'): the session's continuity broke. Every other cut - a whiff, a
// bootstrap stub, the previous handoff's stub - happened and is named at INFO
// on the prepared line (attrs); on the snapshot of 2026-12-01 12:46 the prime
// bootstrap alone is ~25 KB, so stubs are cut on every session start and a
// WARN there would page on every start with nothing about to break. The
// context meter's estimate sends nothing, so on an estimate the same line is
// DEBUG (w2fix D4: the ERROR fired on every meter refresh).
func (r envelopeReport) logCuts(ctx context.Context, log *slog.Logger, req seam.PalaceTurnContextRequest) {
	level := slog.LevelError
	if req.Estimate {
		level = slog.LevelDebug
	}
	for _, cut := range r.cuts {
		if strings.HasPrefix(cut, cutHandoff+":") {
			log.Log(ctx, level, "palace automatic context cut the handoff", "module", "palace", "config_revision", req.ConfigRevision,
				"conversation_id", req.ConversationID, "cause_type", cutCauseFor(r.limit), "handoff_cut", cut, "estimate", req.Estimate,
				"context_bytes", r.bytes, "envelope_cut", strings.Join(r.cuts, ","))
		}
	}
}
