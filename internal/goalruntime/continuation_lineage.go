package goalruntime

import "github.com/jeffpierce/gormlin/internal/seam"

// continuationLineage is where a saved continuation decision sits against the goal's target now.
//
// A decision records the target the goal had when it was made. A move (goals/move.go) rewrites the goal's
// original chat and lists the chats it left in moved_from, so every decision made before the move names a
// chain the goal no longer lives on. Those decisions are still this goal's: they are on its move lineage. What
// they cannot do is run: a goal wake aimed at a chat the goal left is withdrawn at delivery
// (goals.InboxLifecycleCause compares the decision's original with the goal's), and the goal's next step in
// its new chat is a new decision (the Resume the move sends, a child's end, a check-in, a boot's restart
// turn), never a replay of the old one. Only a decision on neither chain is foreign: another agent's, or a
// chain that cannot be read.
type continuationLineage string

const (
	lineageCurrent   continuationLineage = "current_chain"
	lineageMovedFrom continuationLineage = "moved_from"
	lineageForeign   continuationLineage = "foreign"
)

func (r *Runtime) continuationLineage(goalID seam.OpaqueID, d seam.GoalContinuationDecision, current seam.GoalTarget, standing seam.OpaqueID) continuationLineage {
	if continuationTargetOnCurrentChain(d, current, current.PrincipalID, standing) {
		return lineageCurrent
	}
	if standing == "" || d.Target.StandingAgentID != standing || d.Target.Original.StandingAgentID != standing ||
		d.Target.Original.ConversationID == "" || d.Target.Original == current.Original {
		return lineageForeign
	}
	if r.store.GoalMovedFrom(goalID, d.Target.Original.ConversationID) {
		return lineageMovedFrom
	}
	return lineageForeign
}
