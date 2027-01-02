package provider

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// standingGuideWindowShare is the share of the window the standing text may
// take: the quarter OllamaToolWindowPolicy (tool_window.go) already spends on
// the tool catalog, so a small window keeps the rest for the conversation.
const standingGuideWindowShare = 4

// The variants of the one built-in guide a request can carry.
const (
	StandingGuideFull   = "full"   // the whole guide: every normal window
	StandingGuidePrefix = "prefix" // its first section only: a window the whole guide would swamp
	StandingGuideNone   = "none"   // framing and standing block only: no room for any of it
)

// StandingGuideSelection is which form of the guide a request carries and why.
// It holds sizes and a cause, never text.
type StandingGuideSelection struct {
	Variant        string
	Cause          string
	WindowTokens   int64 // 0: unknown, so the whole guide
	GuideBytes     int
	StandingBytes  int
	StandingTokens int64
}

// GuideTokens counts only the built-in guide and the separator that leaves
// with it, never the definition or its replacement framing.
func (s StandingGuideSelection) GuideTokens() int64 {
	if s.GuideBytes == 0 {
		return 0
	}
	return estimateStandingTokens(s.GuideBytes + len(gormlinOperatingPromptSeparator))
}

// RecordEncodedGuide stages the encoder's choice for the attempt's effect
// marker. Estimates and preflight checks are not evidence of delivery.
func (s StandingGuideSelection) RecordEncodedGuide(observer seam.UsageObserver) {
	if o, ok := observer.(interface{ RecordEncodedGuide(int64) }); ok && s.Variant != "" {
		o.RecordEncodedGuide(s.GuideTokens())
	}
}

// WireStandingInstructions is for encoders using the prepared budget. Ollama
// records its final selection separately, after observing the loaded runner.
func WireStandingInstructions(req seam.DispatchRequest) string {
	text, selection := StandingInstructionsForWindow(req, StandingGuideWindow(req))
	selection.RecordEncodedGuide(req.UsageObserver)
	return text
}

// standingGuidePrefix is the one shorter form of the guide: the title and
// opening paragraph before its first section. It is the same bytes on every
// small window (a stable prompt prefix) and a prefix of the whole guide, never
// a second text.
func standingGuidePrefix() string {
	guide := strings.TrimRight(gormlinOperatingPrompt, "\n")
	if i := strings.Index(guide, "\n## "); i >= 0 {
		guide = strings.TrimRight(guide[:i], "\n")
	}
	return guide
}

// estimateStandingTokens is contextplan.EstimateBytes, the one bytes-to-tokens
// rule (contextplan imports this package, so it is repeated here; the Ollama
// window test measures with contextplan's).
func estimateStandingTokens(n int) int64 { return (int64(n) + 2) / 3 }

// StandingGuideWindow is the window the message authority budgeted a request
// against, 0 when it did not. A native thread composes its own instructions
// (provider/codex), so it is never shortened here.
func StandingGuideWindow(req seam.DispatchRequest) int64 {
	if req.ContextBudget == nil || req.Binding.ExecutionMode == seam.ExecutionModeNativeAgent {
		return 0
	}
	return max(req.ContextBudget.WindowTokens, 0)
}

// SmallerWindow is the smaller of two windows where both are known: an
// observed runner smaller than the budget preparation counted wins.
func SmallerWindow(a, b int64) int64 {
	switch {
	case a <= 0:
		return max(b, 0)
	case b <= 0:
		return a
	}
	return min(a, b)
}

// selectStandingGuide picks the guide form for instructions against a window,
// before the request is estimated or encoded. The framing (header, current
// block or explicit revocation, measurement note) is in every form unchanged;
// only the guide ahead of it shrinks, whole to its first section to nothing,
// the first that fits a quarter of the window. An unknown window keeps the
// whole guide: no shrinking on evidence Gormlin does not have.
func selectStandingGuide(instructions string, windowTokens int64) (string, StandingGuideSelection) {
	sel := StandingGuideSelection{WindowTokens: windowTokens}
	text := ComposeStandingAgentInstructions(instructions)
	sel.Variant, sel.Cause = StandingGuideFull, "window_unknown"
	share := windowTokens / standingGuideWindowShare
	switch {
	case windowTokens <= 0:
	case estimateStandingTokens(len(text)) <= share:
		sel.Cause = "guide_fits_share_of_window"
	default:
		short := standingGuidePrefix() + gormlinOperatingPromptSeparator + composeStandingAgentInstructions(instructions)
		if estimateStandingTokens(len(short)) <= share {
			text, sel.Variant, sel.Cause = short, StandingGuidePrefix, "guide_exceeds_share_of_window"
		} else {
			text, sel.Variant, sel.Cause = composeStandingAgentInstructions(instructions), StandingGuideNone, "no_room_for_guide_in_window"
		}
	}
	sel.StandingBytes, sel.StandingTokens = len(text), estimateStandingTokens(len(text))
	if i := strings.Index(text, gormlinOperatingPromptSeparator); i >= 0 && sel.Variant != StandingGuideNone {
		sel.GuideBytes = i
	}
	return text, sel
}

// StandingInstructionsForWindow is RequestStandingInstructions for a request
// whose window the caller knows better than its budget: the Ollama adapter
// passes the runner it observed. A request that carries no instructions returns
// "" and a zero selection.
func StandingInstructionsForWindow(req seam.DispatchRequest, windowTokens int64) (string, StandingGuideSelection) {
	switch {
	case req.AgentDefinition != nil:
		return selectStandingGuide(req.AgentDefinition.EffectiveInstructions(), windowTokens)
	case req.Purpose != "" || !req.Binding.ExecutionMode.Valid():
		return "", StandingGuideSelection{}
	}
	return selectStandingGuide("", windowTokens)
}
