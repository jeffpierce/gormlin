package routing

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Selection names how the member was found for the decided role, as it
// appears in the routing.choice receipt.
const (
	SelectRoleMember  = "role_member"
	suffixNoRole      = "+no_role_member"
	suffixImageFilter = "+image_filter"
	suffixNoImage     = "+no_image_member"
)

// Decision is the member chosen for one message's decided role.
type Decision struct {
	Chosen    int      // index into Pool.Members
	Order     []int    // Chosen first, then the rest in pool order: the fallback sequence
	Role      PoolRole // the role the decision model chose
	Selection string   // SelectRoleMember plus any suffix
	// Effort is the level this turn asks for ("" means inherit the usual
	// sources) and EffortSource is "auto" (from the role) or "pool" (the
	// member's own fixed level). Admission clamps it to what the model accepts.
	Effort       string
	EffortSource string
}

// Pick finds the member for role: among members whose role matches, the
// first in pool order. noImage reports whether member i's route is observed
// not to accept images (unknown is false); it is consulted only when the
// message carries images, and only as a preference. With no member of the
// role, the first candidate is used and the selection says so.
func Pick(pool Pool, role PoolRole, images int, noImage func(i int) bool) (Decision, error) {
	if len(pool.Members) == 0 {
		return Decision{}, fmt.Errorf("pool %q has no members", pool.Name)
	}
	selection := SelectRoleMember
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
	chosen := -1
	for _, i := range candidates {
		if pool.Members[i].EffectiveRole() == role {
			chosen = i
			break
		}
	}
	if chosen < 0 {
		chosen = candidates[0]
		if len(pool.Members) > 1 {
			selection += suffixNoRole
		}
	}
	out := Decision{Chosen: chosen, Role: role, Selection: selection, Order: []int{chosen}}
	for i := range pool.Members {
		if i != chosen {
			out.Order = append(out.Order, i)
		}
	}
	out.Effort, out.EffortSource = EffortFor(pool.Members[chosen], role)
	return out, nil
}

// EffortFor: a fixed member level is used as written; "auto" maps efficient
// to low and capable to high. Admission clamps either to the model's levels.
func EffortFor(m Member, role PoolRole) (level, source string) {
	switch m.Effort {
	case "":
		return "", ""
	case EffortAuto:
		if role == RoleCapable {
			return "high", EffortAuto
		}
		return "low", EffortAuto
	default:
		return m.Effort, "pool"
	}
}

// EffortAsResolved is EffortFor shaped as the effort source the accepted
// request settings consume.
func EffortAsResolved(m Member, role PoolRole) seam.ResolvedEffort {
	level, source := EffortFor(m, role)
	return seam.ResolvedEffort{Value: level, Source: source}
}
