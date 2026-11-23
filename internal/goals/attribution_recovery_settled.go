package goals

import "github.com/jeffpierce/gormlin/internal/seam"

// settledAttributions lists the children of an ended goal whose usage this
// recovery has already attributed (a membership with an origin). Nothing more can be learned about them: the
// goal runs no further work, and usage that arrives late is settled by the
// usage observer, attempt by attempt. Leaving them out is what keeps start-up
// from re-reading every piece of finished work a profile has ever done. A goal
// that can still run work offers every child, as before.
func settledAttributions(g *goal) map[seam.OpaqueID]bool {
	if g.body.State != seam.GoalCompleted && g.body.State != seam.GoalStopped {
		return nil
	}
	settled := make(map[seam.OpaqueID]bool)
	// An attributed attempt is its membership, which names the child origin it was attributed for.
	for _, m := range g.body.Memberships {
		if m.OriginID != "" {
			settled[m.OriginID] = true
		}
	}
	return settled
}
