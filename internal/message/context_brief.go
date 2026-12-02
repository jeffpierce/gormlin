package message

import (
	"github.com/jeffpierce/gormlin/internal/contextbrief"
)

// The exact instructions a brief was written under, named in every receipt
// that carries a brief: the host summary prompt, or compact_controlled's
// handoff argument description for a brief the agent wrote itself.
var (
	summaryInstructionSHA256 = contextbrief.Digest(contextSummaryInstruction)
	handoffInstructionSHA256 = contextbrief.Digest(contextbrief.HandoffInstruction)
)

// briefShape is one brief's receipt facts. The zero shape (no brief produced,
// for example a failed summary) logs null heading lists, never "none missing".
type briefShape struct {
	instructionSHA256 string
	contextbrief.Shape
	checked bool
}

func checkBrief(text, instructionSHA256 string) briefShape {
	return briefShape{instructionSHA256: instructionSHA256, Shape: contextbrief.Check(text), checked: true}
}

// attrs are the keys every brief-carrying receipt gains.
func (b briefShape) attrs() []any {
	sha := b.instructionSHA256
	if sha == "" {
		sha = summaryInstructionSHA256
	}
	var present, missing []string
	if b.checked {
		present, missing = b.Present, b.Missing
	}
	return []any{"instruction_version", contextbrief.Version, "instruction_sha256", sha,
		"brief_headings_present", present, "brief_headings_missing", missing}
}

// warnIncompleteBrief names the headings a brief that now stands in for the
// conversation's history left out. The brief is kept as written (a lossy
// compaction beats a lost one); the next turn continues without those
// sections, so this is a WARN: the next stretch may break for want of them.
func (a *Authority) warnIncompleteBrief(b briefShape, source string, where ...any) {
	if !b.checked || b.Complete() {
		return
	}
	attrs := append([]any{"module", "message", "source", source}, where...)
	attrs = append(attrs, b.attrs()...)
	attrs = append(attrs, "decision", "keep_brief_as_written",
		"effect", "the brief replaces the history as written; the next turn continues without the missing sections")
	a.log.Warn("message: compaction brief missing headings", attrs...)
}
