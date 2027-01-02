package message

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// at is the counted request's size on a window of the given tokens, and the
// tokens the guide form that window selects added to (or took from) the count.
// Only the standing text differs between models, so this equals counting the
// request again on that window to within the one token the bytes-to-tokens
// rounding can move. A window of 0 (unknown) leaves the count as it is.
func (s startSize) at(window int64) (tokens, adjust int64) {
	if s.cause != "" || window <= 0 || s.request.ContextBudget == nil {
		return s.tokens, 0
	}
	adjust = standingTokensAt(s.request, window) - standingTokensAt(s.request, s.request.ContextBudget.WindowTokens)
	return max(s.tokens+adjust, 0), adjust
}

// standingTokensAt is the tokens of standing text req carries when its
// window is window: the guide form provider selects for it.
func standingTokensAt(req seam.DispatchRequest, window int64) int64 {
	sized := withStandingWindow(req, window)
	_, guide := provider.StandingInstructionsForWindow(sized, provider.StandingGuideWindow(sized))
	return guide.StandingTokens
}
