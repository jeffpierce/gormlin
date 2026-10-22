package goals

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func readQuery(exec tools.ExecutionContext, principal seam.OpaqueID, p params, limit int) (seam.GoalReadQuery, error) {
	projection := p.View
	if projection == "" {
		projection = seam.GoalReadCurrent
		if p.History != nil {
			projection = seam.GoalReadDetail
		}
	}
	if projection != seam.GoalReadCurrent && projection != seam.GoalReadDetail {
		return seam.GoalReadQuery{}, errors.New("goal read view must be current or detail")
	}
	if p.Scope != "" && p.Scope != "conversation" && p.Scope != "agent" {
		return seam.GoalReadQuery{}, errors.New("goal read scope must be conversation or agent")
	}
	query := seam.GoalReadQuery{GoalID: p.GoalID, PrincipalID: principal, StandingAgentID: exec.StandingAgentID,
		Limit: limit, Cursor: p.Cursor, Projection: projection, History: p.History}
	if projection == seam.GoalReadDetail && query.History == nil {
		query.History = &seam.GoalHistoryReadQuery{}
	}
	if p.GoalID == "" && p.Scope != "agent" {
		if exec.ConversationTarget.ConversationID == "" {
			return seam.GoalReadQuery{}, errors.New("accepted conversation scope is unavailable")
		}
		query.ConversationID = exec.ConversationTarget.ConversationID
	}
	return query, nil
}
