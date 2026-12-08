package message

import (
	"testing"
)

// Jeff's ruling (2026-12-07): a subagent's spending counts against its parent
// goal's budget. Here every turn goes through the message authority's real
// request admission with a stub provider: the goal's own turn, a child it
// spawned and a Jobs worker of a run it submitted (both entering through
// SendWork, as the spawn tool and the Jobs runner do), and a grandchild the
// child spawned. After each one the parent goal's accounting must hold exactly
// the requests, tokens and spend those turns' provider reported, with complete
// coverage. Removing the goal usage write in request admission fails this.
func TestSubagentRequestsThroughAdmissionAreTheParentGoalsSpend(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	r.report(1000, 100)
	lead := r.turn("goal-conversation", "lead")
	r.expect("the goal's own turn", 1, 1100)

	r.spawn(lead, "origin-child")
	r.report(2000, 200)
	child := r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.expect("a spawned child", 2, 3300)

	r.report(4000, 400)
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.expect("a Jobs worker", 3, 7700)

	r.spawn(child, "origin-grandchild")
	r.report(8000, 800)
	r.work("grandchild-conversation", "helper", goalAdmissionChild(child, "origin-grandchild"))
	r.expect("a grandchild", 4, 16500)

	roles := map[string]int{}
	for _, attempt := range r.accounting().Accounting.Attempts {
		roles[attempt.Membership.WorkRole]++
	}
	if roles["primary"] != 1 || roles["delegated"] != 3 {
		t.Fatalf("goal requests by role %v, want 1 primary and 3 delegated", roles)
	}
}
