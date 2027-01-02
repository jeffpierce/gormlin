package routing

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DroppedWouldForceCompaction is why a candidate left the price comparison:
// its window for this conversation is smaller than the projected input, so
// sending to it would first compact (summarise) the conversation to fit.
const DroppedWouldForceCompaction = "would_force_compaction"

// Why a cost choice fell back to the level's member because of windows.
const (
	WhyAllWouldForceCompaction       = "all_candidates_would_force_compaction"
	WhyAllPricedWouldForceCompaction = "all_priced_candidates_would_force_compaction"
)

// CandidateWindow is the window one candidate has for this conversation, as
// the message authority resolves it (the conversation's window choice and the
// account switch included). Tokens is the raw window and Usable what automatic
// compaction allows before it summarises (window minus reserve); Forces says
// automatic compaction would trigger after GuideAdjustTokens. Tokens is 0 when
// the window could not be resolved, and Unknown then says why: such a
// candidate is never dropped for its window.
type CandidateWindow struct {
	Tokens, Usable    int64
	Source            string
	Unknown           string
	Forces            bool
	GuideAdjustTokens int64
}

// PrefixRequest is the source window recorded with the conversation's last
// counted input, or the exact selection and settings for an inventory lookup.
type PrefixRequest struct {
	Route           *seam.RouteModelCoordinate
	Configured      *int64
	FullInputWindow bool
	WindowTokens    int64
	WindowSource    string
}

// WindowSource resolves member's window and projects the input for it.
type WindowSource func(ctx context.Context, member int, inputs CostInputs) CandidateWindow

// applyWindows stamps each candidate with its window and drops those that
// would force compaction at their own projected sizes (they stay listed).
func applyWindows(ctx context.Context, report *CostReport, windows WindowSource) {
	if windows == nil {
		return
	}
	for i := range report.Candidates {
		c := &report.Candidates[i]
		w := windows(ctx, c.Member, report.Inputs)
		c.GuideAdjustTokens = w.GuideAdjustTokens
		c.WindowChecked, c.WindowTokens, c.UsableTokens, c.WindowSource, c.WindowUnknown = true, w.Tokens, w.Usable, w.Source, w.Unknown
		if w.Tokens > 0 && w.Forces {
			c.Dropped = DroppedWouldForceCompaction
		}
	}
}

// Dropped is how many candidates left the comparison for their window.
func (r CostReport) Dropped() int {
	n := 0
	for _, c := range r.Candidates {
		if c.Dropped != "" {
			n++
		}
	}
	return n
}

// windowsChecked reports whether a window check ran for any candidate.
func (r CostReport) windowsChecked() bool {
	for _, c := range r.Candidates {
		if c.WindowChecked {
			return true
		}
	}
	return false
}

// windowText is the receipt suffix for a candidate whose window was checked:
// ":window=W/usable=U" ("window=unknown" when unresolved) and, when dropped,
// ":dropped=why". Nothing when no window check ran.
func (c CandidateCost) windowText() string {
	if !c.WindowChecked {
		return ""
	}
	out := ":window=unknown"
	if c.WindowTokens > 0 {
		out = ":window=" + strconv.FormatInt(c.WindowTokens, 10) + "/usable=" + strconv.FormatInt(c.UsableTokens, 10)
	}
	if c.GuideAdjustTokens != 0 {
		out += ":guide_adjust=" + strconv.FormatInt(c.GuideAdjustTokens, 10)
	}
	if c.Dropped != "" {
		out += ":dropped=" + c.Dropped
	}
	return out
}
