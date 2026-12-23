package goals

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// CodeGoalAgentAuthority prefixes the refusal of a goal an agent tried to set
// with more authority than it already has, or from work that is not its own.
const CodeGoalAgentAuthority = "ERR-GOAL-AGENT-AUTHORITY"

// CodeGoalReportIncomplete prefixes the refusal of an agent's block or complete
// that lacks what the operator needs to act on it.
const CodeGoalReportIncomplete = "ERR-GOAL-REPORT-INCOMPLETE"

// goalRefusal is a typed tool refusal: code, machine cause, plain sentence.
type goalRefusal struct{ code, cause, detail string }

func (r goalRefusal) Error() string { return fmt.Sprintf("%s (%s): %s", r.code, r.cause, r.detail) }

// agentGoalAuthority checks a goal the agent sets through this tool against
// what the agent already has (project lead, 2026-11-22: a goal an agent sets
// must not grant it greater authority, checked against its role and the
// plan/project/full access mode). Only the standing agent's own primary work
// may set one; every permission must name a tool its role grants and its
// conversation's access mode can reach. Constraints only narrow, so they are
// free text. It returns the host record kept on the creation receipt.
func agentGoalAuthority(exec tools.ExecutionContext, defs func() []tools.ToolDefinition, p params) (*seam.GoalAgentAuthority, error) {
	tier := exec.PermissionTier.Tier
	role := ""
	if exec.Admitted != nil {
		role = exec.Admitted.Role
	}
	authority := &seam.GoalAgentAuthority{StandingAgentID: exec.StandingAgentID, Role: role, PermissionTier: tier}
	err := checkAgentGoal(exec, defs, p.Permissions)
	logAgentGoalAuthority(exec, p, authority, err)
	if err != nil {
		return nil, err
	}
	return authority, nil
}

func checkAgentGoal(exec tools.ExecutionContext, defs func() []tools.ToolDefinition, permissions []string) error {
	if worker, kind := delegatedWork(exec); worker {
		return goalRefusal{CodeGoalAgentAuthority, "worker_cannot_set_goal", "only a standing agent working in its own conversation can set a goal; this turn is " + kind + " work. Report through your task (task_complete, dag task_hold) instead"}
	}
	if exec.AcceptedOrigin == nil || exec.AcceptedOrigin.Kind != "local-gui" || exec.AcceptedOrigin.Work != nil {
		// The agent id alone proves nothing (gormlin_bugs:141: work can run as
		// agent:prime:main), so only an interactive turn of the conversation
		// itself may set a goal; wakes and other host work may not.
		return goalRefusal{CodeGoalAgentAuthority, "not_interactive_turn", "a goal can be set only from an interactive turn of your own conversation, not from a wake or other host work; this turn's origin is " + originKind(exec)}
	}
	tier := exec.PermissionTier.Tier
	if !tier.Valid() {
		return goalRefusal{CodeGoalAgentAuthority, "access_mode_unavailable", "this turn's access mode (plan, project or full) is not recorded, so the goal cannot be checked against it"}
	}
	if tier == seam.PermissionTierPlan {
		return goalRefusal{CodeGoalAgentAuthority, "plan_mode", "in Plan mode a goal starts from a plan the operator approves (the plan tool), not from goal create"}
	}
	for _, raw := range permissions {
		subject := strings.TrimSpace(raw)
		if subject == "" || defs == nil {
			return goalRefusal{CodeGoalAgentAuthority, "permission_not_a_tool", fmt.Sprintf("permission %q cannot be checked; an agent-set goal's permissions name tools you already have, like \"exec\", \"fs.write\" or \"palace_memory.save\"", raw)}
		}
		resolved, err := tools.ResolveAdmitted("goal permission", []string{subject}, defs())
		if err != nil {
			return goalRefusal{CodeGoalAgentAuthority, "permission_not_a_tool", fmt.Sprintf("permission %q is not a tool subject; an agent-set goal's permissions name tools you already have, like \"exec\", \"fs.write\" or \"palace_memory.save\"; put other limits under constraints", raw)}
		}
		for _, pair := range resolved.Subjects() {
			if pair == "*" {
				if !exec.Admitted.Allows("*", "*") || tier != seam.PermissionTierFull {
					return goalRefusal{CodeGoalAgentAuthority, "permission_outside_role", fmt.Sprintf("permission %q grants every tool; only an agent whose role has every tool, in Full access, may name it", raw)}
				}
				continue
			}
			family, action, _ := strings.Cut(pair, ".")
			if !exec.Admitted.Allows(family, action) {
				return goalRefusal{CodeGoalAgentAuthority, "permission_outside_role", fmt.Sprintf("permission %q names %s, which your role (%s) does not grant", raw, pair, exec.Admitted.Role)}
			}
			if ok, why := tools.AcceptedTierCanReach(exec, family, action); !ok {
				return goalRefusal{CodeGoalAgentAuthority, "permission_outside_access_mode", fmt.Sprintf("permission %q names %s, which this conversation's %s access mode does not allow (%s)", raw, pair, tier, why)}
			}
		}
	}
	return nil
}

// delegatedWork reports whether this turn is a worker's: a spawned child, a
// Jobs (DAG) task, its review rework, or work under a parent's goal. Such work
// may not set a goal that outlives its task.
func delegatedWork(exec tools.ExecutionContext) (bool, string) {
	if exec.GoalExecution != nil && exec.GoalExecution.WorkRole == "delegated" {
		return true, "delegated goal"
	}
	if exec.AcceptedOrigin == nil || exec.AcceptedOrigin.Work == nil {
		return false, ""
	}
	work := exec.AcceptedOrigin.Work
	switch {
	case work.OriginKind == "child":
		return true, "spawned child"
	case work.Producer.Kind == seam.DAGRunWorkProducerKind:
		return true, "Jobs task"
	case work.Producer.Kind == "review.feedback":
		return true, "Jobs task rework"
	}
	return false, ""
}

func originKind(exec tools.ExecutionContext) string {
	if exec.AcceptedOrigin == nil {
		return "unknown"
	}
	if exec.AcceptedOrigin.Work != nil {
		return exec.AcceptedOrigin.Kind + "/" + exec.AcceptedOrigin.Work.OriginKind + "/" + exec.AcceptedOrigin.Work.Producer.Kind
	}
	return exec.AcceptedOrigin.Kind
}

// agentReportComplete enforces what an agent's block or complete must carry,
// so the operator can act on it from the Goals card.
func agentReportComplete(exec tools.ExecutionContext, p params) error {
	var err error
	switch p.Action {
	case "complete":
		if strings.TrimSpace(p.Summary) == "" || len(p.Evidence) == 0 {
			err = goalRefusal{CodeGoalReportIncomplete, "complete_needs_evidence", "complete needs a result summary and at least one evidence_refs entry (a commit, receipt, job or file you observed)"}
		}
	case "block":
		if strings.TrimSpace(p.BlockerKind) == "" || strings.TrimSpace(p.BlockerCause) == "" || strings.TrimSpace(p.BlockerNeeds) == "" {
			err = goalRefusal{CodeGoalReportIncomplete, "block_needs_cause_and_ask", "block needs blocker_kind, a concrete blocker_cause and blocker_needs (what you need from the operator)"}
		}
	}
	if r, ok := err.(goalRefusal); ok {
		slog.Info("goals: agent goal report refused", "receipt", true, "module", "goals", "decision_point", "agent_goal_report",
			"action", p.Action, "goal_id", p.GoalID, "standing_agent_id", exec.StandingAgentID, "conversation_id", exec.ConversationTarget.ConversationID,
			"operation_id", exec.OperationID, "decision", "refused", "cause", r.cause)
	}
	return err
}

func logAgentGoalAuthority(exec tools.ExecutionContext, p params, authority *seam.GoalAgentAuthority, err error) {
	attrs := []any{"receipt", true, "module", "goals", "decision_point", "agent_goal_authority", "action", p.Action,
		"standing_agent_id", exec.StandingAgentID, "conversation_id", exec.ConversationTarget.ConversationID, "operation_id", exec.OperationID,
		"role", authority.Role, "permission_tier", authority.PermissionTier, "permissions", len(p.Permissions), "constraints", len(p.Constraints)}
	attrs = append(attrs, "origin", originKind(exec))
	if err != nil {
		cause := "unknown"
		if r, ok := err.(goalRefusal); ok {
			cause = r.cause
		}
		slog.Info("goals: agent goal refused", append(attrs, "decision", "refused", "cause", cause, "detail", err.Error())...)
		return
	}
	slog.Info("goals: agent goal authority checked", append(attrs, "decision", "admitted")...)
}
