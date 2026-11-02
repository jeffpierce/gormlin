package routing

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rule names, as they appear in the routing.choice receipt.
const (
	RuleHintDeep      = "hint_deep"
	RuleHintQuick     = "hint_quick"
	RuleLongOrFiles   = "long_or_documents"
	RuleContinuation  = "continuation"
	RuleShortPlain    = "short_plain"
	RuleDefault       = "default"
	suffixNoTier      = "+no_tier_member"
	suffixImageFilter = "+image_filter"
	suffixNoImage     = "+no_image_member"
)

// Decision is one deterministic choice.
type Decision struct {
	Chosen int      // index into Pool.Members
	Order  []int    // Chosen first, then the rest in pool order: the fallback sequence
	Rule   string   // the rule that fired, with any member-selection suffix
	Tier   PoolTier // tier the rule asked for
	// Effort is the level this turn asks for ("" means inherit the usual sources)
	// and EffortSource is "auto" (derived from the tier) or "pool" (the member's
	// own fixed level). Admission clamps it to what the model accepts.
	Effort       string
	EffortSource string
}

// Choose picks one member of the pool. noImage reports whether member i's
// route is observed not to accept images (unknown is false); it is consulted
// only when the message carries images, and only as a preference: a pool whose
// members all report no image input still chooses by tier, and the rule says so.
func Choose(pool Pool, sig Signals, noImage func(i int) bool) (Decision, error) {
	if len(pool.Members) == 0 {
		return Decision{}, fmt.Errorf("pool %q has no members", pool.Name)
	}
	tier, rule := tierFor(sig)
	candidates := make([]int, len(pool.Members))
	for i := range candidates {
		candidates[i] = i
	}
	if sig.ImageCount > 0 && noImage != nil {
		var capable []int
		for _, i := range candidates {
			if !noImage(i) {
				capable = append(capable, i)
			}
		}
		switch {
		case len(capable) == 0:
			rule += suffixNoImage
		case len(capable) < len(candidates):
			candidates, rule = capable, rule+suffixImageFilter
		}
	}
	chosen := -1
	for _, i := range candidates {
		if pool.Members[i].EffectiveTier() == tier {
			chosen = i
			break
		}
	}
	if chosen < 0 {
		chosen = candidates[0]
		if len(pool.Members) > 1 {
			rule += suffixNoTier
		}
	}
	out := Decision{Chosen: chosen, Rule: rule, Tier: tier, Order: []int{chosen}}
	for i := range pool.Members {
		if i != chosen {
			out.Order = append(out.Order, i)
		}
	}
	out.Effort, out.EffortSource = EffortFor(pool.Members[chosen], tier)
	return out, nil
}

// tierFor applies the rules in order; the first match wins.
func tierFor(sig Signals) (tier PoolTier, rule string) {
	switch {
	case sig.Hint == "deep":
		return TierDeep, RuleHintDeep
	case sig.Hint == "quick":
		return TierQuick, RuleHintQuick
	case sig.MessageChars >= LongChars || sig.DocumentCount > 0:
		return TierDeep, RuleLongOrFiles
	case sig.Continuation:
		return TierQuick, RuleContinuation
	case sig.MessageChars <= ShortChars && sig.ImageCount == 0:
		return TierQuick, RuleShortPlain
	default:
		return TierStandard, RuleDefault
	}
}

// EffortFor: a fixed member level is used as written; "auto" maps the tier to
// low, medium or high. Admission clamps either to the model's advertised levels.
func EffortFor(m Member, tier PoolTier) (level, source string) {
	switch m.Effort {
	case "":
		return "", ""
	case EffortAuto:
		return map[PoolTier]string{TierQuick: "low", TierStandard: "medium", TierDeep: "high"}[tier], EffortAuto
	default:
		return m.Effort, "pool"
	}
}

// EffortAsResolved is EffortFor shaped as the effort source the accepted
// request settings consume.
func EffortAsResolved(m Member, tier PoolTier) seam.ResolvedEffort {
	level, source := EffortFor(m, tier)
	return seam.ResolvedEffort{Value: level, Source: source}
}
