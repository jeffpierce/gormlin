package dag

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	if actor == rulerHostRetry {
		return "the host (automatic retry after a transient provider failure)"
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
	return "; ruling_bytes=" + strconv.Itoa(len(by.Reason))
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

// reviewRuler qualifies who rules. The operator's surfaces always may, with an
// optional reason. A dag tool call may rule when the caller may rule on the run
// (mayRule): the agent that submitted it, from its conversation or a
// context-rollover successor, or any agent above it in the spawn chain up to
// Prime. A worker of the run or any other agent is refused. The reason is
// optional from everyone; one over 4096 bytes is cut, not refused.
func (s *Store) reviewRuler(ctx context.Context, cmd seam.DAGTaskCommand) (ruler, error) {
	by := commandRuler(cmd)
	by.Reason = s.boundRulingText(cmd.RunID, cmd.TaskID, string(cmd.Action), by.Reason)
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
	notParent := held("review_hold_not_parent", notYoursText+" "+summary+". The hold is unchanged and waits for one of them.")
	if cmd.Actor == nil {
		return ruler{}, s.refuseRuling(ctx, cmd, "review_hold_not_parent", notParent)
	}
	accepted, err := s.readAcceptedCaller(ctx, *cmd.Actor)
	if err != nil {
		return ruler{}, err
	}
	allowed, via, err := s.mayRule(ctx, parent, accepted)
	if err != nil {
		return ruler{}, err
	}
	if !allowed {
		return ruler{}, s.refuseRuling(ctx, cmd, "review_hold_not_parent", notParent)
	}
	s.log.Info("DAG ruling authority", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action, "via", via,
		"conversation_id", accepted.ConversationID, "standing_agent_id", accepted.StandingAgentID)
	by.ConversationID, by.StandingAgentID = accepted.ConversationID, accepted.StandingAgentID
	return by, nil
}

// boundRulingText cuts a ruling's text to maxRulingReason bytes on a character
// boundary and logs that it did. A long text is never a refusal.
func (s *Store) boundRulingText(runID, taskID seam.OpaqueID, action, text string) string {
	if len(text) <= maxRulingReason {
		return text
	}
	cut := maxRulingReason
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	s.log.Info("DAG ruling text truncated", "module", "dag", "run_id", runID, "task_id", taskID, "action", action, "bytes", len(text), "kept_bytes", cut,
		"effect", "the ruling was recorded with the first part of its text")
	return text[:cut]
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
