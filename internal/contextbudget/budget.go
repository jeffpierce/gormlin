// Package contextbudget owns the shared usable-context arithmetic and policy.
// InputWindowTokens is the provider's raw input limit; output limits and total
// session budgets are separate quantities and must not be substituted here.
package contextbudget

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"math"
)

// DefaultPolicy implements the current operator defaults. Reserve defaults
// combine the earlier implementation's 48k blorp estimate and 10% window margin;
// those are defaults, not measurements of this route or operation. A route's
// reply maximum is incorporated by Reserve and can raise the result.
var DefaultPolicy = FromSettings(nil)

// FromSettings uses the accepted configuration value. Nil or legacy zero
// settings select the one authoritative default; ConfigAuthority validates
// explicit edits before they can reach an accepted operation.
func FromSettings(settings *seam.ContextCompactionSettings) Policy {
	value := seam.DefaultContextCompactionSettings()
	if settings != nil && settings.Validate() == nil {
		value = *settings
	}
	return Policy{WarnAt: value.WarnAt, HardAt: value.HardAt, BlorpReserveTokens: value.BlorpReserveTokens, WindowMarginFraction: value.WindowMarginFraction}
}

func (p Policy) Settings() seam.ContextCompactionSettings {
	return seam.ContextCompactionSettings{WarnAt: p.WarnAt, HardAt: p.HardAt, BlorpReserveTokens: p.BlorpReserveTokens, WindowMarginFraction: p.WindowMarginFraction}
}

// Policy thresholds are fractions of usable input context. WarnAt is
// inclusive; HardAt is strict because automatic summarization starts only
// after the usable budget is exceeded.
type Policy struct {
	WarnAt               float64
	HardAt               float64
	BlorpReserveTokens   int64
	WindowMarginFraction float64
}

// Budget is derived from an exact raw model input window and an explicit
// reserve. A zero value carries no window and is not a viable budget.
type Budget struct {
	InputWindowTokens  int64
	ReplyReserveTokens int64
	UsableTokens       int64
	Viable             bool
	// ReserveCapped is true when the policy reserve or reply maximum would
	// have taken more than half the window and was capped at half.
	ReserveCapped bool
}

// ReserveCappedReason labels a measurement whose reserve was capped at half
// the window so a small window still has a usable budget to compact against.
const ReserveCappedReason = "reserve_capped_at_half_window"

// New derives usable = input window - reply/controlled-compaction reserve.
// It leaves unusable arithmetic explicit rather than clamping negative space.
func New(inputWindowTokens, replyReserveTokens int64) Budget {
	b := Budget{InputWindowTokens: inputWindowTokens, ReplyReserveTokens: replyReserveTokens}
	if inputWindowTokens <= 0 || replyReserveTokens < 0 || replyReserveTokens >= inputWindowTokens {
		return b
	}
	b.UsableTokens = inputWindowTokens - replyReserveTokens
	b.Viable = b.UsableTokens > 0
	return b
}

// Reserve returns F, the larger of the controlled-compaction reserve and the
// route's reply maximum, never more than half the window. Uncapped, the 48k
// default made every window up to ~53k tokens non-viable, so automatic
// compaction silently never ran there. Capped, every positive window keeps at
// least half of itself usable; with the defaults, windows from ~120k tokens up
// (and any reply maximum under half the window) are unchanged. It is a policy
// default, not a provider observation.
func (p Policy) Reserve(inputWindowTokens, replyMaxTokens int64) int64 {
	reserve, _ := p.reserve(inputWindowTokens, replyMaxTokens)
	return reserve
}

func (p Policy) reserve(inputWindowTokens, replyMaxTokens int64) (int64, bool) {
	if inputWindowTokens <= 0 || replyMaxTokens < 0 || p.BlorpReserveTokens < 0 ||
		math.IsNaN(p.WindowMarginFraction) || math.IsInf(p.WindowMarginFraction, 0) || p.WindowMarginFraction < 0 {
		return -1, false
	}
	ceiling := inputWindowTokens / 2
	if p.BlorpReserveTokens > ceiling || replyMaxTokens > ceiling {
		return ceiling, true
	}
	remaining := ceiling - p.BlorpReserveTokens
	marginValue := math.Ceil(float64(inputWindowTokens) * p.WindowMarginFraction)
	// Saturate against the policy cap before any float-to-int conversion. A
	// valid but enormous margin must not disable compaction by overflowing.
	if math.IsInf(marginValue, 0) || marginValue > float64(remaining) {
		return ceiling, true
	}
	margin := int64(marginValue)
	if margin > remaining { // float rounding near int64 boundaries
		return ceiling, true
	}
	return max(p.BlorpReserveTokens+margin, replyMaxTokens), false
}

// ForWindow combines the raw provider input limit with a reply output maximum
// and this policy's controlled-compaction reserve.
func (p Policy) ForWindow(inputWindowTokens, replyMaxTokens int64) Budget {
	reserve, capped := p.reserve(inputWindowTokens, replyMaxTokens)
	b := New(inputWindowTokens, reserve)
	b.ReserveCapped = capped && b.Viable
	return b
}

// Percent returns the fill of usable context. It accepts estimates or a
// provider-observed input count; callers must label which evidence they pass.
func (b Budget) Percent(usedTokens int64) (float64, bool) {
	if !b.Viable || usedTokens < 0 {
		return 0, false
	}
	return 100 * float64(usedTokens) / float64(b.UsableTokens), true
}

// AutoSummarize is true only after input exceeds usable space.
func (p Policy) AutoSummarize(b Budget, usedTokens int64) bool {
	from, ok := p.AutoSummarizeFrom(b)
	return ok && usedTokens >= from
}

// AutoSummarizeFrom is the smallest token count AutoSummarize fires on: the
// first count above HardAt of the usable budget. It is the one compaction
// threshold; a provider that compacts by itself (Codex's
// model_auto_compact_token_limit) is configured with this number.
func (p Policy) AutoSummarizeFrom(b Budget) (int64, bool) {
	if !b.Viable || !p.Valid() || math.IsNaN(p.HardAt) || math.IsInf(p.HardAt, 0) {
		return 0, false
	}
	limit := math.Floor(p.HardAt * float64(b.UsableTokens))
	if limit >= math.MaxInt64-1 {
		return 0, false
	}
	return int64(limit) + 1, true
}

// Valid reports whether thresholds form a usable policy.
func (p Policy) Valid() bool {
	return p.WarnAt >= 0 && p.WarnAt <= p.HardAt && p.HardAt > 0
}
