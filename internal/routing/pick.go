package routing

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Selection names how the member was found for the decided level, as it
// appears in the routing.choice receipt.
const (
	SelectLevelMember  = "level_member"
	// SelectCacheCost: Auto's cheapest member at or above the level (cost.go).
	SelectCacheCost    = "cache_cost"
	suffixNearestLevel = "+nearest_level"
	suffixImageFilter  = "+image_filter"
	suffixNoImage      = "+no_image_member"
)

// Decision is the member chosen for one message's decided level.
type Decision struct {
	Chosen    int    // index into Pool.Members
	Order     []int  // Chosen first, then the rest in pool order: the fallback sequence
	Level     int    // the level the decision model chose
	// JudgedEffort is the effort the decision model judged for the message
	// (EffortLevels), applied to every member whose effort is "auto".
	JudgedEffort string
	Selection string // SelectLevelMember plus any suffix
	// Effort is the level this turn asks for ("" means inherit the usual
	// sources) and EffortSource is "auto" (from the level) or "pool" (the
	// member's own fixed level). Admission clamps it to what the model accepts.
	Effort       string
	EffortSource string
	// ChosenBy and Cost are set when Auto chose by expected cost
	// (ChooseByCost): Level is then the minimum level and Chosen may sit above it.
	ChosenBy string
	Cost     *CostReport
}

// Pick finds the member for level: the first member in pool order whose
// level matches; with none, the member whose level is nearest (the lower on a
// tie), and the selection says so. For Auto, whose members carry the lowest
// level mapped to their price group, nearest-lower is exactly the price
// mapping round(level*(k-1)/3). noImage reports whether member i's route is
// observed not to accept images (unknown is false); it is consulted only
// when the message carries images, and only as a preference.
func Pick(pool Pool, level int, judgedEffort string, images int, noImage func(i int) bool) (Decision, error) {
	if len(pool.Members) == 0 {
		return Decision{}, fmt.Errorf("pool %q has no members", pool.Name)
	}
	selection := SelectLevelMember
	candidates := make([]int, len(pool.Members))
	for i := range candidates {
		candidates[i] = i
	}
	if images > 0 && noImage != nil {
		var capable []int
		for _, i := range candidates {
			if !noImage(i) {
				capable = append(capable, i)
			}
		}
		switch {
		case len(capable) == 0:
			selection += suffixNoImage
		case len(capable) < len(candidates):
			candidates, selection = capable, selection+suffixImageFilter
		}
	}
	chosen, distance := -1, 0
	for _, i := range candidates {
		// Exact is 0; n below costs 2n and n above 2n+1, so a lower level wins a tie.
		d := pool.Members[i].LevelOf() - level
		switch {
		case d < 0:
			d = -2 * d
		case d > 0:
			d = 2*d + 1
		}
		if chosen < 0 || d < distance {
			chosen, distance = i, d
		}
	}
	if distance != 0 {
		selection += suffixNearestLevel
	}
	out := Decision{Chosen: chosen, Level: level, JudgedEffort: judgedEffort, Selection: selection, Order: []int{chosen}}
	for i := range pool.Members {
		if i != chosen {
			out.Order = append(out.Order, i)
		}
	}
	out.Effort, out.EffortSource = EffortFor(pool.Members[chosen], judgedEffort)
	return out, nil
}

// EffortFor: a fixed member effort is used as written; "auto" is the effort
// the decision model judged for this message (judged, one of EffortLevels;
// "" when none was judged, which inherits the usual sources). Admission clamps
// either to the chosen model's advertised levels (ResolveConcreteEffort).
func EffortFor(m Member, judged string) (effort, source string) {
	switch m.Effort {
	case "":
		return "", ""
	case EffortAuto:
		if judged == "" {
			return "", ""
		}
		return judged, EffortAuto
	default:
		return m.Effort, "pool"
	}
}

// EffortAsResolved is EffortFor shaped as the effort source the accepted
// request settings consume.
func EffortAsResolved(m Member, judged string) seam.ResolvedEffort {
	effort, source := EffortFor(m, judged)
	return seam.ResolvedEffort{Value: effort, Source: source}
}
