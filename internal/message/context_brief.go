package message

import (
	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The exact instructions a brief was written under, named in every receipt
// that carries one: the host summary prompt (summaryFormat), or
// compact_controlled's handoff argument description for a brief the agent
// wrote itself.
var handoffBriefFormat = summaryFormat{version: contextbrief.Version, instruction: contextbrief.HandoffInstruction,
	sha256: contextbrief.Digest(contextbrief.HandoffInstruction)}

// briefShape is one brief's receipt facts. The zero shape (no brief produced,
// for example a failed summary) logs null heading lists, never "none missing".
type briefShape struct {
	format summaryFormat
	contextbrief.Shape
	checked bool
}

func checkBrief(text string, format summaryFormat) briefShape {
	return briefShape{format: format, Shape: contextbrief.Check(text), checked: true}
}

// attrs are the keys every brief-carrying receipt gains.
func (b briefShape) attrs() []any {
	format := b.format
	if format.version == "" {
		format = briefSummaryFormat
	}
	var present, missing, empty []string
	if b.checked {
		present, missing, empty = b.Present, b.Missing, b.Empty
	}
	return []any{"instruction_version", format.version, "instruction_sha256", format.sha256,
		"brief_headings_present", present, "brief_headings_missing", missing, "brief_headings_empty", empty}
}

// warnIncompleteBrief names the headings a brief that now stands in for the
// conversation's history left out or left empty. The brief is kept as written
// (a lossy compaction beats a lost one); the next turn continues without those
// sections, so this is a WARN: the next stretch may break for want of them. A
// summary resumed under the legacy prompt was never asked for the headings.
func (a *Authority) warnIncompleteBrief(b briefShape, source string, where ...any) {
	if !b.checked || b.Complete() || !b.format.brief() {
		return
	}
	attrs := append([]any{"module", "message", "source", source}, where...)
	attrs = append(attrs, b.attrs()...)
	attrs = append(attrs, "decision", "keep_brief_as_written",
		"effect", "the brief replaces the history as written; the next turn continues without the missing or empty sections")
	a.log.Warn("message: compaction brief missing headings", attrs...)
}

// carriedBrief is what a chunk's brief must carry forward: the rolling brief,
// or before the first chunk the prior checkpoint's brief the source extends.
func carriedBrief(base seam.DispatchRequest, rolling string) string {
	if rolling != "" {
		return rolling
	}
	return base.ContextSummary
}

// noteBriefCarry checks a rolling brief against the previous chunk's: every
// quote under REQUESTS and RULINGS and every id under IN FLIGHT must still be
// named. A drop is kept (never refused) and WARNed; the items themselves are
// transcript text, so they go to DEBUG only, each cut to 160 bytes.
func (a *Authority) noteBriefCarry(job *dispatchJob, format summaryFormat, chunk int, previous, next string) {
	if !format.brief() || previous == "" {
		return
	}
	carry := contextbrief.CheckCarry(previous, next)
	log := a.log.With("module", "message", "operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID)
	if len(carry.Dropped) == 0 {
		log.Debug("message: compaction brief carried every item", "chunk", chunk, "items_checked", carry.Checked,
			"instruction_version", format.version)
		return
	}
	log.Warn("message: compaction brief dropped items", "conversation_id", job.cmd.ConversationID, "chunk", chunk,
		"items_checked", carry.Checked, "items_dropped", len(carry.Dropped), "instruction_version", format.version,
		"decision", "keep_brief_as_written",
		"effect", "the next stretch continues without these requests, rulings or in-flight ids unless it finds them in the transcript")
	dropped := make([]string, 0, len(carry.Dropped))
	for _, item := range carry.Dropped {
		dropped = append(dropped, truncateCause(item, 160))
	}
	log.Debug("message: compaction brief dropped items detail", "chunk", chunk, "dropped", dropped)
}
