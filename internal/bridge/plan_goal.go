package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// planGoalMaker creates the one goal an approved plan makes, through the same
// revisioned goal owner the Goals page uses. The operator's approval is the
// direct human request. Repeated approval names the same accepted plan and
// reserved goal, rather than treating a command ID as persistent replay state.
type planGoalMaker struct {
	deps Deps
	log  *slog.Logger
}

func (m planGoalMaker) PrepareGoal(ctx context.Context, conversation string) (seam.ConversationCoordinate, []seam.ReplacedGoal, error) {
	reader, ok := m.deps.Conversations.(interface {
		ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
	})
	if !ok || m.deps.Endpoint == nil || m.deps.GoalAuthority == nil {
		return seam.ConversationCoordinate{}, nil, fmt.Errorf("persistent plan goals are unavailable")
	}
	coordinate, err := reader.ReadConversationCoordinate(ctx, seam.OpaqueID(conversation))
	if err != nil {
		return coordinate, nil, err
	}
	prior, err := m.liveGoals(ctx, m.deps.Endpoint.PrincipalID, coordinate)
	if err != nil {
		return coordinate, nil, err
	}
	out := make([]seam.ReplacedGoal, 0, len(prior))
	for _, g := range prior {
		out = append(out, seam.ReplacedGoal{GoalID: string(g.GoalID), Objective: g.Spec.Objective})
	}
	return coordinate, out, nil
}

func (m planGoalMaker) CreateGoal(ctx context.Context, in plan.GoalFromPlan) (plan.GoalCreated, error) {
	if m.deps.GoalAuthority == nil || m.deps.Endpoint == nil || in.Approval == nil {
		return plan.GoalCreated{}, fmt.Errorf("persistent plan goal authority is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return plan.GoalCreated{}, err
	}
	a := in.Approval
	target := newGoalTarget(m.deps.Endpoint.PrincipalID, a.Target.StandingAgentID, a.Target)
	command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: in.Objective, Steps: in.Steps, Target: target,
			CompletionCriteria: []string{"The objective is met and the work is verified; finish with an explicit completion and a result summary. Every step done does not complete the goal by itself."},
			Constraints:        []string{"Follow the operator-approved plan (delivered in the conversation) and keep the steps current with goal progress."}}}
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: m.deps.Endpoint.PrincipalID, SourceConversationID: seam.OpaqueID(in.ConversationID), DirectHumanRequest: true, DeferKickoff: true,
		PlanOrigin: &seam.GoalPlanOrigin{ConversationID: in.ConversationID, ToolCallID: in.ToolCallID, GoalID: a.GoalID}, PlanRecovery: in.Recover}
	receipt, err := m.deps.GoalAuthority.ApplyGoal(ctx, command, caller)
	created := plan.GoalCreated{Replaced: append([]seam.ReplacedGoal(nil), in.Replaced...), Settled: append([]string(nil), a.SettledPredecessors...)}
	if receipt.GoalID != "" {
		created.GoalID = string(receipt.GoalID)
	}
	if err != nil {
		var missing *seam.PlanGoalMissingError
		created.Missing = errors.As(err, &missing)
		return created, fmt.Errorf("plan goal %s creation/reconciliation did not settle: %w", a.GoalID, err)
	}
	if receipt.State != seam.GoalActive {
		return created, fmt.Errorf("plan goal %s exists but is %s; use its goal controls before resuming this approval", a.GoalID, receipt.State)
	}
	if in.Progress != nil {
		if err := in.Progress(created); err != nil {
			return created, err
		}
	}
	for _, old := range a.Predecessors {
		settled := false
		for _, id := range created.Settled {
			if id == old.GoalID {
				settled = true
				break
			}
		}
		if settled {
			continue
		}
		if err := ctx.Err(); err != nil {
			return created, err
		}
		page, err := m.deps.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{PrincipalID: caller.PrincipalID, GoalID: seam.OpaqueID(old.GoalID), Projection: seam.GoalReadCurrent, Limit: 1})
		if err != nil {
			return created, err
		}
		if len(page.Goals) != 1 {
			return created, fmt.Errorf("new goal %s exists; predecessor %s cannot be observed", a.GoalID, old.GoalID)
		}
		g := page.Goals[0]
		if g.State == seam.GoalCompleted {
			created.Settled = append(created.Settled, old.GoalID)
			if in.Progress != nil {
				if err := in.Progress(created); err != nil {
					return created, err
				}
			}
			continue
		}
		// Repeating Stop also retries cancellation dispatch if state was committed
		// before its running work settled. Never equate stopped with cancelled work.
		stop := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalStop, GoalID: g.GoalID, GoalRevision: g.Revision,
			Reason: fmt.Sprintf("superseded by plan %s; new goal %s", in.ToolCallID, a.GoalID)}
		if _, err := m.deps.GoalAuthority.ApplyGoal(ctx, stop, caller); err != nil {
			return created, fmt.Errorf("new goal %s exists; stopping predecessor %s is incomplete: %w", a.GoalID, old.GoalID, err)
		}
		created.Replaced = append(created.Replaced, old)
		created.Settled = append(created.Settled, old.GoalID)
		if in.Progress != nil {
			if err := in.Progress(created); err != nil {
				return created, err
			}
		}
	}
	return created, nil
}

// Read every page before acceptance. Query by agent so unavailable successor
// resolution cannot silently disappear behind the conversation filter.
func (m planGoalMaker) liveGoals(ctx context.Context, principal seam.OpaqueID, coordinate seam.ConversationCoordinate) ([]seam.GoalView, error) {
	q := seam.GoalReadQuery{PrincipalID: principal, StandingAgentID: coordinate.StandingAgentID, ExcludeCompleted: true, Projection: seam.GoalReadCurrent, Limit: 100}
	var out []seam.GoalView
	for pages := 0; pages < 1000; pages++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reply, err := m.deps.GoalAuthority.ReadGoal(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, g := range reply.Goals {
			if g.State == seam.GoalStopped || g.State == seam.GoalCompleted {
				continue
			}
			if g.Target.ChainState == "unavailable" {
				return nil, fmt.Errorf("cannot establish predecessor set: goal %s target is unavailable", g.GoalID)
			}
			if g.Target.Current.ConversationID == coordinate.ConversationID {
				out = append(out, g)
			}
		}
		if reply.NextCursor == "" {
			return out, nil
		}
		if reply.NextCursor == q.Cursor {
			return nil, fmt.Errorf("goal listing did not advance")
		}
		q.Cursor = reply.NextCursor
	}
	return nil, fmt.Errorf("predecessor discovery exceeded 1000 pages; no approval effects started")
}
