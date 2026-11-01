// Package contextbudget owns the shared usable-context arithmetic and policy.
// InputWindowTokens is the provider's raw input limit; output limits and total
// session budgets are separate quantities and must not be substituted here.
package contextbudget

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"math"
	"strconv"
)

// DefaultPolicy implements the current operator defaults. Reserve defaults
// combine the quarry's historical 48k blorp estimate and 10% window margin;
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
	if inputWindowTokens <= 0 || replyMaxTokens < 0 || p.BlorpReserveTokens < 0 || p.WindowMarginFraction < 0 {
		return -1, false
	}
	marginValue := math.Ceil(float64(inputWindowTokens) * p.WindowMarginFraction)
	if math.IsNaN(marginValue) || math.IsInf(marginValue, 0) || marginValue >= float64(math.MaxInt64-p.BlorpReserveTokens) {
		return -1, false
	}
	margin := int64(marginValue)
	controlled := p.BlorpReserveTokens + margin
	if controlled < p.BlorpReserveTokens {
		return -1, false
	}
	reserve := max(controlled, replyMaxTokens)
	if ceiling := inputWindowTokens / 2; reserve > ceiling {
		return ceiling, true
	}
	return reserve, false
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

// ControlledRecommended is true at or above the warning threshold.
func (p Policy) ControlledRecommended(b Budget, usedTokens int64) bool {
	percent, ok := b.Percent(usedTokens)
	return ok && p.Valid() && percent >= p.WarnAt*100
}

// AutoSummarize is true only after input exceeds usable space.
func (p Policy) AutoSummarize(b Budget, usedTokens int64) bool {
	percent, ok := b.Percent(usedTokens)
	return ok && p.Valid() && percent > p.HardAt*100
}

// Valid reports whether thresholds form a usable policy.
func (p Policy) Valid() bool {
	return p.WarnAt >= 0 && p.WarnAt <= p.HardAt && p.HardAt > 0
}

// Stamp formats a provider-observed occupancy. Unobserved or non-viable values
// never become a fabricated percentage, and a real over-100% fill is retained.
func (p Policy) Stamp(b Budget, usedTokens *int64) string {
	if usedTokens == nil {
		return "ctx not observed (no provider-observed input count)"
	}
	percent, ok := b.Percent(*usedTokens)
	if !ok {
		return "ctx used " + strconv.FormatInt(*usedTokens, 10) + " (no viable usable budget for this window)"
	}
	base := fmt.Sprintf("ctx %.1f%% usable (used %d / usable %d)", percent, *usedTokens, b.UsableTokens)
	if p.ControlledRecommended(b, *usedTokens) {
		return base + " · CONTROLLED COMPACTION RECOMMENDED"
	}
	return base
}

// EstimateStamp labels a caller's estimate as an estimate, keeping it distinct
// from Stamp's caller-qualified provider-observed use in keyframes.
func (p Policy) EstimateStamp(b Budget, estimatedTokens int64) string {
	if !b.Viable || estimatedTokens < 0 {
		return "ctx estimate unavailable (no viable usable budget or a negative estimate)"
	}
	percent, _ := b.Percent(estimatedTokens)
	stamp := fmt.Sprintf("ctx estimate %.1f%% usable (estimated input %d / usable %d)", percent, estimatedTokens, b.UsableTokens)
	if p.ControlledRecommended(b, estimatedTokens) {
		stamp += " · CONTROLLED COMPACTION RECOMMENDED"
	}
	return stamp
}
