package seam

import "time"

// GoalReferenceContext is an informational projection of a goal scoped to
// the exact accepted conversation. It is not an execution snapshot and grants
// no admission, attribution, or lifecycle authority.
type GoalReferenceContext struct {
	GoalID        OpaqueID               `json:"goal_id"`
	Revision      uint64                 `json:"revision"`
	State         GoalState              `json:"state"`
	Spec          GoalSpec               `json:"spec"`
	Blocker       *GoalBlocker           `json:"blocker,omitempty"`
	CurrentTarget ConversationCoordinate `json:"current_target"`
	ObservedAt    time.Time              `json:"observed_at"`
}
