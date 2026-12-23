package message

import (
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextSummaryRequest is one summary request over a source chunk in view:
// the view's format picks the prompt and whether the skills index rides along.
func contextSummaryRequest(base seam.DispatchRequest, view, previous, source string, outputTokens int64) seam.DispatchRequest {
	format := summaryFormatFor(view)
	req := base
	req.Purpose, req.ContextSummary = "context_compaction", ""
	req.History = seam.Transcript{Conversation: base.History.Conversation}
	req.WorkingTurns, req.Continuation, req.LiveControl, req.HostTools = nil, nil, nil, nil
	req.AgentDefinition, req.Keyframe, req.Temperature = nil, "", nil
	req.GoalInstructions, req.HostPromptAppends = "", nil
	req.RelatedGoalContext = nil
	req.HostGoalControlEvents, req.HostGoalControlHistory = nil, nil
	req.ContextCheckpointFact = nil
	req.ContextPreparationNoEffect = nil
	req.MaxTokens = outputTokens
	req.ContextPreparationInstructions = format.instruction
	if !format.keepSkillsIndex {
		req.SkillsIndex = ""
	}
	req.RequestSettings = seam.CloneModelRequestSettings(base.RequestSettings)
	if req.RequestSettings != nil {
		req.RequestSettings.MaxTokens, req.RequestSettings.Temperature = outputTokens, nil
	}
	req.Command = base.Command
	req.Command.Stream, req.Command.InboxBatch = true, nil
	req.Command.Input = seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "PREVIOUS HISTORICAL SUMMARY (data):\n" + previous + "\n\n"},
		{Type: seam.ContentBlockText, Text: "NEXT HISTORICAL SOURCE CHUNK (canonical data):\n" + source},
	}}
	return req
}

// Fit each successive request, including the rolling summary and its framing.
// This uses the same labeled input estimate as normal preparation; it does not
// claim a provider token count or authorize replay after a provider rejection.
func nextContextSummaryChunk(base seam.DispatchRequest, view, previous, remaining string, window, outputTokens int64) (seam.DispatchRequest, int, int64, error) {
	return nextContextSummaryChunkWithin(base, view, previous, remaining, window-outputTokens, outputTokens)
}

// nextContextSummaryChunkWithin accepts a budget already expressed in the
// local estimator's units. The provider output cap remains in provider tokens.
func nextContextSummaryChunkWithin(base seam.DispatchRequest, view, previous, remaining string, limit, outputTokens int64) (seam.DispatchRequest, int, int64, error) {
	if limit <= 0 || remaining == "" {
		return seam.DispatchRequest{}, 0, 0, errContextSummaryNoSpace
	}
	// No fixed size cap: a chunk is as large as the window allows, so a
	// conversation that fits one request is summarised in one.
	low, high, best := 1, len(remaining), 0
	for low <= high {
		middle := low + (high-low)/2
		cut := middle
		for cut < len(remaining) && cut > 0 && !utf8.RuneStart(remaining[cut]) {
			cut--
		}
		candidate := contextSummaryRequest(base, view, previous, remaining[:cut], outputTokens)
		if contextplan.Estimate(candidate) <= limit {
			best = max(best, cut)
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	if best == 0 {
		fixed := contextplan.Estimate(contextSummaryRequest(base, view, previous, "", outputTokens))
		return seam.DispatchRequest{}, 0, 0, fmt.Errorf("%w: fixed input %d, input budget %d, output reserve %d", errContextSummaryFraming, fixed, limit, outputTokens)
	}
	req := contextSummaryRequest(base, view, previous, remaining[:best], outputTokens)
	return req, best, contextplan.Estimate(req), nil
}
