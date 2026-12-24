package seam

import (
	"context"
	"slices"
)

// PalaceToolContextService is the automatic Palace lookup for a batch of tool
// calls: the message lookup's databases and recall, asked with
// PalaceTurnContextRequest.Prompt built from the calls (tools.PalaceCue).
type PalaceToolContextService interface {
	// LookupPalaceForTools returns nil when there is no Palace to ask.
	LookupPalaceForTools(context.Context, PalaceTurnContextRequest) (PalaceToolContext, error)
}

// PalaceToolContext is one finished lookup. Finding a memory is not showing
// it: a lookup the turn never delivers must not count as shown.
type PalaceToolContext interface {
	// Show renders what the conversation has not seen in the last 20 minutes,
	// in the automatic context's own form, and records it as shown. Text is ""
	// when nothing is left. Call it only when the text goes to the model.
	Show() (text string, shown []PalaceShownMemory)
}

// LiveHostPromptAppends leaves out the tool-call memories whose tool result a
// summary took out of working. Without it a long turn would carry every one of
// them past each compaction, at the front of what is left.
func LiveHostPromptAppends(appends []HostPromptAppend, working *WorkingTurnSequence) []HostPromptAppend {
	if working == nil {
		return appends
	}
	return slices.DeleteFunc(slices.Clone(appends), func(addition HostPromptAppend) bool {
		return addition.ToolMemory && !slices.ContainsFunc(working.Turns, func(turn WorkingTurn) bool {
			return turn.Sequence == addition.AfterSequence
		})
	})
}

// PalaceShownMemory names one memory for the receipt; never its text.
type PalaceShownMemory struct {
	Database string
	MemoryID int64
	Arm      string
}
