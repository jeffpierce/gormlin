package dag

import (
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const causeNoHigherMember = "review_no_higher_member"

// poolChoice is the member a pool task attempt runs on, with the level it was
// chosen at (stored on the attempt) and the member's account and model.
type poolChoice struct {
	Member  seam.RouteModelCoordinate
	Effort  string
	Notes   []string
	Level   int
	Account string
	Model   string
}

// escalatedPick is the pool's cheapest member at or above target: the lowest
// member level that is at least target, first in pool order on a tie. ok is
// false when no member answers at that level or higher.
func escalatedPick(pool routing.Pool, target int) (routing.Decision, bool) {
	best := -1
	for _, m := range pool.Members {
		if l := m.LevelOf(); l >= target && (best < 0 || l < best) {
			best = l
		}
	}
	if best < 0 {
		return routing.Decision{}, false
	}
	d, err := routing.Pick(pool, best, "", 0, nil)
	return d, err == nil
}

// pendingPick is the decision a pending order asks for: the pool member a
// ruling chose (its own level, ladder bound bypassed), else the cheapest
// member at or above minLevel.
func pendingPick(pool routing.Pool, p *pendingEscalation, minLevel int) (routing.Decision, bool) {
	if p.MemberIndex == nil {
		return escalatedPick(pool, minLevel)
	}
	idx := *p.MemberIndex
	if idx < 0 || idx >= len(pool.Members) {
		return routing.Decision{}, false
	}
	level := pool.Members[idx].LevelOf()
	if level < 0 {
		level = 0
	}
	d, err := routing.Pick(pool, level, "", 0, nil)
	if err != nil {
		return d, false
	}
	d.Chosen, d.Order = idx, []int{idx}
	for i := range pool.Members {
		if i != idx {
			d.Order = append(d.Order, i)
		}
	}
	d.Effort, d.EffortSource = routing.EffortFor(pool.Members[idx], "")
	return d, true
}
