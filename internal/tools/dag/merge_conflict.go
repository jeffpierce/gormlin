package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	dagcore "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mergeConflictStore interface {
	ReadMergeConflict(context.Context, dagcore.MergeConflictKey, dagcore.MergeConflictQualifier) (dagcore.MergeConflictSnapshot, error)
	RefreshMergeConflict(context.Context, dagcore.MergeConflictKey, seam.OpaqueID, dagcore.MergeConflictQualifier) (dagcore.MergeConflictRefreshReceipt, error)
	ResolveMergeConflict(context.Context, dagcore.MergeResolution, dagcore.MergeConflictQualifier) (dagcore.MergeResolutionReceipt, error)
}

type mergeGoalReader interface {
	ReadGoal(context.Context, seam.GoalReadQuery) (seam.GoalReadReply, error)
}

type mergeConflictReadReply struct {
	dagcore.MergeConflictSnapshot
	// Reconstruction can fail after a snapshot was qualified. Keep its
	// identity available with the exact cause so the owner can refresh.
	ReconstructionError *seam.TypedError `json:"reconstruction_error,omitempty"`
}

func mergeConflict(ctx context.Context, cfg Config, p params, actor seam.LiveControlActor, accepted seam.Accepted) (_ any, err error) {
	defer func() {
		if err != nil {
			logMergeToolRefusal(ctx, p, actor, accepted, err)
			var failure seam.TypedError
			if errors.As(err, &failure) && failure.UnderlyingCause.Type != "" {
				err = fmt.Errorf("%s: %w", failure.UnderlyingCause.Type, err)
			}
		}
	}()
	if cfg.MergeConflicts == nil {
		return nil, mergeOwnerRefusal("merge_conflict_unavailable", "The DAG merge conflict store is unavailable.")
	}
	// Check the host-stamped caller against the accepted operation's durable
	// tool fact and origin, including a work-origin principal on a wake.
	if err := cfg.Store.ValidateDAGReplayActor(ctx, actor, cfg.Endpoint); err != nil {
		return nil, err
	}
	key := dagcore.MergeConflictKey{RunID: p.RunID, TaskID: p.TaskID, HoldID: p.HoldID}
	qualify := func(ctx context.Context, owner dagcore.MergeConflictOwner) error {
		return qualifyMergeOwner(ctx, cfg, actor, accepted, owner)
	}
	switch p.Action {
	case "merge_conflict_read":
		snapshot, err := cfg.MergeConflicts.ReadMergeConflict(ctx, key, qualify)
		var cause seam.TypedError
		if err != nil {
			if snapshot.HoldID == "" || !errors.As(err, &cause) {
				return nil, err
			}
			logMergeToolRefusal(ctx, p, actor, accepted, err)
			return mergeConflictReadReply{snapshot, &cause}, nil
		}
		return mergeConflictReadReply{MergeConflictSnapshot: snapshot}, nil
	case "merge_conflict_refresh":
		return cfg.MergeConflicts.RefreshMergeConflict(ctx, key, actor.OperationID, qualify)
	default:
		return cfg.MergeConflicts.ResolveMergeConflict(ctx, dagcore.MergeResolution{
			MergeConflictKey: key, Into: p.Into, Tip: p.Tip, Commit: p.Commit, OperationID: actor.OperationID,
		}, qualify)
	}
}

func qualifyMergeOwner(ctx context.Context, cfg Config, actor seam.LiveControlActor, accepted seam.Accepted, owner dagcore.MergeConflictOwner) error {
	principal := seam.OpaqueID(owner.Principal)
	if principal == "" || principal != actor.PrincipalID {
		return mergeOwnerRefusal("merge_conflict_owner_principal", "The accepted caller belongs to a different principal than the run.")
	}
	var target seam.GoalTarget
	if owner.GoalID != "" {
		var err error
		target, err = ReadMergeGoalTarget(ctx, cfg.MergeOwnerGoals, owner, true)
		if err != nil {
			return err
		}
	} else {
		if cfg.MergeOwnerTargets == nil {
			return mergeOwnerRefusal("merge_conflict_owner_unavailable", "The submitting conversation authority is unavailable.")
		}
		var err error
		target, err = cfg.MergeOwnerTargets.ResolveGoalTarget(ctx, principal, owner.Parent.StandingAgentID, owner.Parent)
		if err != nil {
			return errors.Join(mergeOwnerRefusal("merge_conflict_owner_unavailable", "The submitting conversation's current target could not be read."), err)
		}
		if target.Original != owner.Parent {
			return mergeOwnerRefusal("merge_conflict_owner_unavailable", "The observed target does not name the original submitting conversation.")
		}
	}
	caller := seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID,
		HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	if target.PrincipalID != principal || (target.ChainState != "current" && target.ChainState != "committed_successors") ||
		target.StandingAgentID != caller.StandingAgentID || caller.ConversationID == "" || caller.HeadID == "" || target.Current != caller {
		return mergeOwnerRefusal("merge_conflict_not_owner", "Only the current, exact owning orchestrator can use this merge hold.")
	}
	return nil
}

// ReadMergeGoalTarget verifies the same attributed owner for the tool and
// for host composition of the conflict wake.
func ReadMergeGoalTarget(ctx context.Context, goals mergeGoalReader, owner dagcore.MergeConflictOwner, requireActive bool) (seam.GoalTarget, error) {
	principal := seam.OpaqueID(owner.Principal)
	if goals == nil || principal == "" || owner.GoalID == "" || owner.GoalRevision == 0 {
		return seam.GoalTarget{}, mergeOwnerRefusal("merge_conflict_goal_unavailable", "The run's attributed goal authority is unavailable.")
	}
	page, err := goals.ReadGoal(ctx, seam.GoalReadQuery{
		GoalID: owner.GoalID, PrincipalID: principal, Limit: 1, Projection: seam.GoalReadCurrent,
	})
	if err != nil {
		return seam.GoalTarget{}, errors.Join(mergeOwnerRefusal("merge_conflict_goal_unavailable", "The exact attributed goal could not be read."), err)
	}
	if len(page.Goals) != 1 || page.Goals[0].GoalID != owner.GoalID || page.Goals[0].Revision < owner.GoalRevision {
		return seam.GoalTarget{}, mergeOwnerRefusal("merge_conflict_goal_unverified", "The exact attributed goal and its revision could not be verified.")
	}
	goal := page.Goals[0]
	if requireActive && goal.State != seam.GoalActive {
		return seam.GoalTarget{}, mergeOwnerRefusal("merge_conflict_goal_inactive", "The attributed goal is not active.")
	}
	t := goal.Target
	if live, ok := goals.(interface {
		ReadMergeConflictWakeTarget(context.Context, seam.OpaqueID, seam.OpaqueID, bool) (seam.GoalTarget, error)
	}); ok {
		t, err = live.ReadMergeConflictWakeTarget(ctx, principal, owner.GoalID, requireActive)
		if err != nil {
			return seam.GoalTarget{}, err
		}
		if t.Original != goal.Target.Original {
			return seam.GoalTarget{}, mergeOwnerRefusal("merge_conflict_goal_unverified", "The goal owner changed while checking the conflict.")
		}
	}
	if t.PrincipalID != principal || (t.ChainState != "current" && t.ChainState != "committed_successors") ||
		t.StandingAgentID == "" || t.Original.StandingAgentID != t.StandingAgentID || t.Current.StandingAgentID != t.StandingAgentID ||
		t.Original.ConversationID == "" || t.Current.ConversationID == "" || t.Current.HeadID == "" {
		return seam.GoalTarget{}, mergeOwnerRefusal("merge_conflict_goal_unverified", "The attributed goal's resolved target could not be verified.")
	}
	return t, nil
}

func mergeOwnerRefusal(cause, message string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/dag", Type: cause}}
}

func logMergeToolRefusal(ctx context.Context, p params, actor seam.LiveControlActor, accepted seam.Accepted, err error) {
	var typed seam.TypedError
	cause := "internal_failure"
	if errors.As(err, &typed) {
		cause = typed.UnderlyingCause.Type
	}
	slog.WarnContext(ctx, "DAG merge conflict tool refused", "module", "dag", "action", p.Action, "run_id", p.RunID,
		"task_id", p.TaskID, "hold_id", p.HoldID, "operation_id", actor.OperationID, "caller_principal_id", actor.PrincipalID,
		"caller_conversation_id", accepted.ConversationID, "cause", cause)
}
