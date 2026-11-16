package dag

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Who rules on a review hold. Agents escalate to the person only the holds
// they cannot handle themselves, so the run's parent agent rules on its own
// run's holds; the operator rules from Board or Jobs on any run.
const (
	rulerOperator    = "operator"
	rulerParentAgent = "parent_agent"
	maxRulingReason  = 4096
)

// ruler is the qualified author of one review-hold ruling. The parent agent
// is named by its conversation, standing agent and the tool call's operation.
type ruler struct {
	Actor           string
	ConversationID  seam.OpaqueID
	StandingAgentID seam.OpaqueID
	OperationID     seam.OpaqueID
	Reason          string
}

// rulerLabel is the plain name for an actor in run-log text and outcomes.
func rulerLabel(actor string) string {
	if actor == rulerParentAgent {
		return "the agent that started this run"
	}
	return actor
}

func ruling(cmd seam.DAGTaskCommand, by ruler, answered string) *seam.DAGOperatorReceipt {
	return &seam.DAGOperatorReceipt{Action: cmd.Action, Actor: by.Actor, Reason: answered, RulingReason: by.Reason,
		ConversationID: by.ConversationID, StandingAgentID: by.StandingAgentID, CreatedAt: time.Now().UTC()}
}

// rulingNote is the ruler's reason as run-log text, cut like other log reasons.
func rulingNote(by ruler) string {
	if by.Reason == "" {
		return ""
	}
	return "; reason: " + summarize80(by.Reason)
}

// commandRuler is the ruler a command names before its caller is read again:
// the reservation write of a reviewer rerun uses it, and the ruling's own
// write then records the qualified ruler.
func commandRuler(cmd seam.DAGTaskCommand) ruler {
	by := ruler{Actor: rulerOperator, Reason: strings.TrimSpace(cmd.Reason)}
	if cmd.FromAgent && cmd.Actor != nil {
		by.Actor, by.StandingAgentID, by.OperationID = rulerParentAgent, cmd.Actor.StandingAgentID, cmd.Actor.OperationID
	}
	return by
}

// reviewRuler qualifies who rules. The operator's surfaces always may, with
// an optional reason. A dag tool call may rule only from the run's parent
// agent: the standing agent that submitted the run, in that conversation or
// its context-rollover successor (the lineage that also publishes the run's
// artifacts). A worker of the run or any other conversation is refused. The
// parent agent must give a reason.
func (s *Store) reviewRuler(ctx context.Context, cmd seam.DAGTaskCommand) (ruler, error) {
	by := commandRuler(cmd)
	if len(by.Reason) > maxRulingReason {
		return ruler{}, invalid("review_ruling_reason_bound", "The ruling's reason exceeds 4096 bytes; shorten it. The hold is unchanged.")
	}
	if !cmd.FromAgent {
		return by, nil
	}
	var parent seam.ConversationCoordinate
	summary := "this task is not held by a reviewer"
	if err := s.admissionRead(ctx, cmd.RunID, func(r *runDoc) error {
		parent = r.Parent
		if t := r.task(cmd.TaskID); t != nil {
			if h := reviewHoldDescription(r, t); h != nil {
				summary = h.Summary
			}
		}
		return nil
	}); err != nil {
		return ruler{}, err
	}
	notParent := held("review_hold_not_parent", "Only the agent that started this run, from its own conversation, or the operator in Board or Jobs may rule on a review hold. "+
		summary+". The hold is unchanged and waits for one of them.")
	if cmd.Actor == nil {
		return ruler{}, s.refuseRuling(ctx, cmd, "review_hold_not_parent", notParent)
	}
	accepted, err := s.readAcceptedCaller(ctx, *cmd.Actor)
	if err != nil {
		return ruler{}, err
	}
	isParent, err := s.parentLineageHas(ctx, parent, accepted)
	if err != nil {
		return ruler{}, err
	}
	if !isParent {
		return ruler{}, s.refuseRuling(ctx, cmd, "review_hold_not_parent", notParent)
	}
	if by.Reason == "" {
		return ruler{}, s.refuseRuling(ctx, cmd, "review_ruling_reason_required", invalid("review_ruling_reason_required",
			"A ruling on a review hold needs a reason: pass text saying why (for example what you fixed and how you verified it). The hold is unchanged."))
	}
	by.ConversationID, by.StandingAgentID = accepted.ConversationID, accepted.StandingAgentID
	return by, nil
}

func (s *Store) readAcceptedCaller(ctx context.Context, actor seam.LiveControlActor) (seam.Accepted, error) {
	if s.acceptedCaller != nil {
		return s.acceptedCaller(ctx, actor)
	}
	return s.conversations.ReadAcceptedToolCaller(ctx, actor)
}

// refuseRuling writes the receipt of a refused agent ruling. The reason's
// length is logged, never its text.
func (s *Store) refuseRuling(ctx context.Context, cmd seam.DAGTaskCommand, cause string, refusal error) error {
	s.admissionLogger(ctx).Info("DAG review-hold ruling refused", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action,
		"cause", cause, "reason_bytes", len(strings.TrimSpace(cmd.Reason)), "receipt", true, "effect", "hold unchanged")
	return refusal
}
