package seam

// GoalAgentAuthority is the host's record that a standing agent set a goal
// through its goal tool, and what that goal was checked against: the agent's
// own role tools and the conversation's access mode at that moment. The goal
// grants nothing beyond them. Its continuation turns are ordinary turns of the
// same agent in the same conversation, so they resolve role and access mode
// afresh from the operator's settings, never from the goal.
type GoalAgentAuthority struct {
	StandingAgentID OpaqueID       `json:"standing_agent_id"`
	Role            string         `json:"role"`
	PermissionTier  PermissionTier `json:"permission_tier"`
}

// GoalCreator names who set a goal, for the Goals card: the operator, or a
// standing agent through its goal tool.
type GoalCreator struct {
	Actor           GoalActor `json:"actor"`
	StandingAgentID OpaqueID  `json:"standing_agent_id,omitempty"`
	// SetByAgentTool is true when the agent set the goal through its goal tool
	// after the host checked it against the agent's own authority.
	SetByAgentTool bool `json:"set_by_agent_tool"`
}
