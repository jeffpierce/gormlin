package goals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "goals"

// schema is the tool input schema; the budget basis enum is filled from the one
// list of selectable bases.
var schema = strings.Replace(schemaTemplate, "%BASES%", basisEnumJSON(), 1)

func basisEnumJSON() string {
	names := make([]string, len(seam.GoalSelectableBases))
	for i, b := range seam.GoalSelectableBases {
		names[i] = string(b)
	}
	out, _ := json.Marshal(names)
	return string(out)
}

const schemaTemplate = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["action"],
  "properties": {
    "action": {
      "type": "string",
      "enum": ["read", "create", "revise", "progress", "block", "complete", "pause", "stop", "resume", "tag"],
      "description": "read lists or reads goals; create starts a new goal and omits goal_id and goal_revision; tag adds one running job to an existing active goal and takes only goal_id and job_id; every other action mutates one exact existing goal and supplies both goal_id and goal_revision."
    },
    "goal_id": {
      "type": "string",
      "description": "Required for every mutation except create. Use the exact ID from accepted goal context or a returned goal view; use read only when that identity is not already available."
    },
    "job_id": {"type": "string", "description": "tag only: the job_id of a running command job or the run_id of a running Jobs run. The goal then waits for that job and continues on its result, as for work it started itself; stopping the goal cancels it."},
    "goal_revision": {
      "type": "integer",
      "minimum": 1,
      "description": "Required for every mutation except create. Use the observed revision from accepted host goal context or a returned goal view. It records provenance; the owner serializes against current state and does not refuse solely because the observation is older."
    },
    "objective": {"type": "string", "description": "create/revise only: the goal objective."},
    "completion_criteria": {"type": "array", "items": {"type": "string"}, "description": "create/revise only: completion criteria."},
    "constraints": {"type": "array", "items": {"type": "string"}, "description": "create/revise only: retained constraints, in plain words. Constraints only narrow the work."},
    "permissions": {"type": "array", "items": {"type": "string"}, "description": "create/revise only: permitted tools. On create each entry names a tool subject your role grants and this conversation's access mode allows: a family (\"exec\") or family.action (\"fs.write\", \"palace_memory.save\"). Anything else is refused; put other limits under constraints."},
    "budgets": {
      "type": "array",
      "description": "create/revise only: explicit goal budgets. observed_tokens counts tokens not read from cache (new input, cache writes and output); conversation re-read from cache is not counted. A budget is checked at each turn boundary on what has been measured so far; requests still running are counted at a later boundary.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["budget_id", "kind", "limit", "unit"],
        "properties": {
          "budget_id": {"type": "string"},
          "kind": {"type": "string", "enum": ["elapsed_time", "observed_tokens", "spend"]},
          "limit": {"type": "string"},
          "unit": {"type": "string"},
          "basis": {"type": "string", "enum": %BASES%}
        }
      }
    },
    "steps": {
      "type": "array",
      "maxItems": 50,
      "description": "create/revise only: the goal's whole ordered step list, which is this conversation's todo list (at most 50 steps, each text at most 200 characters). To change only the steps, send action revise with just goal_id, goal_revision and steps; the rest of the goal is kept. Replaces the previous list.",
      "items": {"type": "object", "additionalProperties": false, "required": ["text"], "properties": {"text": {"type": "string", "minLength": 1, "maxLength": 200}, "status": {"type": "string", "enum": ["pending", "in_progress", "done"], "description": "Defaults to pending."}}}
    },
    "step_updates": {
      "type": "array",
      "description": "progress only: set the status of existing steps by 1-based position, e.g. [{\"step\":2,\"status\":\"done\"}]. Use with a summary of the observed work. All steps done does not complete the goal; use complete with a result summary.",
      "items": {"type": "object", "additionalProperties": false, "required": ["step", "status"], "properties": {"step": {"type": "integer", "minimum": 1}, "status": {"type": "string", "enum": ["pending", "in_progress", "done"]}}}
    },
    "summary": {"type": "string", "description": "progress/complete only: report observed work or the completion claim."},
    "evidence_refs": {"type": "array", "items": {"type": "string"}, "description": "progress/complete only: references supporting the report (commit, receipt, job id, file). complete needs at least one."},
    "blocker_kind": {"type": "string", "description": "block only: kind of observed blocker."},
    "blocker_cause": {"type": "string", "description": "block only: concrete observed cause."},
    "blocker_needs": {"type": "string", "description": "block only, required: what you need from the operator to continue."},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "read only: maximum number of returned goals."},
    "cursor": {"type": "string", "description": "read only: opaque goal-list cursor returned by the prior page; never pages a goal's history."},
    "view": {"type": "string", "enum": ["current", "detail"], "description": "read only: current (default) returns saved scope/state, latest progress and budget observations without history/accounting. detail returns bounded, resumable saved history for an exact goal_id, or a marked selection catalog when no goal_id is supplied. History pages do not recompute live accounting."},
    "history": __GOAL_HISTORY_READ_SCHEMA__,
    "scope": {"type": "string", "enum": ["conversation", "agent"], "description": "read only: lists default to this accepted conversation; agent explicitly lists the accepted standing agent's goals across conversations. Exact goal_id reads retain principal/agent scope."}
  }
}`

type params struct {
	Action       string                     `json:"action"`
	GoalID       seam.OpaqueID              `json:"goal_id"`
	Revision     uint64                     `json:"goal_revision"`
	Objective    string                     `json:"objective"`
	Criteria     []string                   `json:"completion_criteria"`
	Constraints  []string                   `json:"constraints"`
	Permissions  []string                   `json:"permissions"`
	Budgets      []seam.GoalBudget          `json:"budgets"`
	Steps        *[]seam.GoalStep           `json:"steps"`
	StepUpdates  []seam.GoalStepUpdate      `json:"step_updates"`
	Summary      string                     `json:"summary"`
	Evidence     []seam.OpaqueID            `json:"evidence_refs"`
	BlockerKind  string                     `json:"blocker_kind"`
	BlockerCause string                     `json:"blocker_cause"`
	BlockerNeeds string                     `json:"blocker_needs"`
	Limit        int                        `json:"limit"`
	Cursor       string                     `json:"cursor"`
	View         seam.GoalReadProjection    `json:"view"`
	Scope        string                     `json:"scope"`
	History      *seam.GoalHistoryReadQuery `json:"history"`
	JobID        seam.OpaqueID              `json:"job_id"`
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: FamilyName, InputSchema: goalReadSchema(), Description: "Manage persistent goals for this conversation. On your own judgment, with no human request needed, you may create a goal for this conversation (one at a time), report progress, block it (blocker_kind, a concrete blocker_cause, and blocker_needs: what you need from the operator), and complete it (a result summary and at least one evidence_refs entry). A goal you set grants nothing you do not already have: its permissions must name tools your role grants that this conversation's access mode allows, and its turns run under the same role and access mode. Only an interactive turn of this conversation can create one (not a wake, a spawned child or a Jobs task), and in Plan mode a goal starts from an approved plan instead. These still need a clear human request in the current delivered input: pause, resume, stop, and revising anything beyond the steps; tool arguments cannot assert that authorization. The operator can pause or stop any goal, and a stopped goal stays stopped. Goal targets are fixed to this exact conversation and standing agent. Reads are scoped to the accepted principal and standing agent. For a non-create mutation, include the exact goal_id and observed goal_revision from accepted goal context or an already returned goal view; read only if those are unavailable. The revision is provenance, not a stale-write gate: the owner serializes each command against latest state and preserves later accepted edits. Create omits goal_id and goal_revision. To make a job that is already running (a command job or a Jobs run started before the goal existed) part of a goal, call tag with only goal_id and job_id. Read defaults to a current conversation view. For saved history use view detail and an exact goal_id, then continue history.next_cursor within history.cursor until complete; the outer next_cursor pages only goal selections. JSON fragments retain offsets, whole-record SHA256 and total bytes. If record_changed is true, discard earlier fragments of that old digest and restart the record at the supplied zero offset. No history page authorizes goal work or mutation."}
}

func Register(registry *tools.Registry) {
	if registry != nil {
		registry.MustMountFamily(tools.JobsFamily, tools.Member{Prefix: "goal_", Def: Definition(), Handler: handlerWith(registry.Definitions)})
	}
}

// Handler is the goal tool without a registry: an agent create that names
// permissions is refused, because they cannot be checked against tools.
func Handler() tools.RichHandler { return handlerWith(nil) }

// handlerWith reads the registry's tool definitions (defs) to check an
// agent-set goal's permissions against real tool subjects.
func handlerWith(defs func() []tools.ToolDefinition) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		exec := tools.ExecutionContextFrom(ctx)
		if exec.GoalAuthority == nil || exec.OperationID == "" || exec.AcceptedOrigin == nil || exec.StandingAgentID == "" || call.ID == "" {
			return tools.ToolResult{}, errors.New("goal authority or accepted caller provenance is unavailable")
		}
		var p params
		if len(call.Arguments) > 64<<10 {
			return tools.ToolResult{}, errors.New("goal arguments exceed bound")
		}
		dec := json.NewDecoder(bytes.NewReader(call.Arguments))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			return tools.ToolResult{}, errors.New("invalid goal arguments")
		}
		if dec.Decode(&struct{}{}) != io.EOF {
			return tools.ToolResult{}, errors.New("trailing goal arguments")
		}
		principal := exec.AcceptedOrigin.Endpoint.PrincipalID
		var out any
		var err error
		if p.Action == "tag" {
			out, err = tagJob(ctx, exec, call, principal, p)
		} else if p.Action == "read" {
			limit := p.Limit
			if limit == 0 {
				limit = 25
			}
			query, queryErr := readQuery(exec, principal, p, limit)
			if queryErr != nil {
				return tools.ToolResult{}, queryErr
			}
			out, err = exec.GoalAuthority.ReadGoal(ctx, query)
		} else {
			command, caller, buildErr := buildCommand(exec, call.ID, principal, p)
			if buildErr != nil {
				return tools.ToolResult{}, buildErr
			}
			if buildErr = agentReportComplete(exec, p); buildErr != nil {
				return tools.ToolResult{}, buildErr
			}
			if command.Action == seam.GoalCreate {
				if caller.AgentAuthority, buildErr = agentGoalAuthority(exec, defs, p); buildErr != nil {
					return tools.ToolResult{}, buildErr
				}
			}
			if p.Action == "revise" && p.Steps != nil && p.Objective == "" {
				if buildErr = reviseStepsOnly(ctx, exec, principal, p, &command); buildErr != nil {
					return tools.ToolResult{}, buildErr
				}
			}
			receipt, applyErr := exec.GoalAuthority.ApplyGoal(ctx, command, caller)
			out, err = seam.NewGoalCommandOutcome(receipt, applyErr), applyErr
			if receipt.ReceiptID != "" {
				err = nil
			}
		}
		if err != nil {
			return tools.ToolResult{}, err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if len(raw) > 128<<10 {
			return tools.ToolResult{}, errors.New("goal response exceeds bounded read size")
		}
		return tools.TextResult(string(raw)), nil
	}
}

func buildCommand(exec tools.ExecutionContext, callID string, principal seam.OpaqueID, p params) (seam.GoalCommand, seam.GoalCommandContext, error) {
	actions := map[string]seam.GoalAction{"create": seam.GoalCreate, "revise": seam.GoalRevise, "progress": seam.GoalProgressAction, "block": seam.GoalBlockAction, "complete": seam.GoalComplete, "pause": seam.GoalPause, "stop": seam.GoalStop, "resume": seam.GoalResume}
	action, ok := actions[p.Action]
	if !ok {
		return seam.GoalCommand{}, seam.GoalCommandContext{}, errors.New("unknown goal action")
	}
	commandRaw, _ := json.Marshal([]string{"goal-command-v1", string(exec.OperationID), callID})
	sum := sha256.Sum256(commandRaw)
	command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(hex.EncodeToString(sum[:])), Action: action, GoalID: p.GoalID, GoalRevision: p.Revision}
	if action == seam.GoalCreate || action == seam.GoalRevise {
		if exec.ConversationTarget.ConversationID == "" || exec.ConversationTarget.StandingAgentID != exec.StandingAgentID {
			return command, seam.GoalCommandContext{}, errors.New("exact accepted conversation target is unavailable")
		}
		var steps []seam.GoalStep
		if p.Steps != nil {
			steps = append(steps, *p.Steps...)
		}
		command.Spec = &seam.GoalSpec{Steps: steps, Objective: p.Objective, CompletionCriteria: append([]string(nil), p.Criteria...), Constraints: append([]string(nil), p.Constraints...), Permissions: append([]string(nil), p.Permissions...), Budgets: append([]seam.GoalBudget(nil), p.Budgets...), Target: seam.GoalTarget{StandingAgentID: exec.StandingAgentID, Original: exec.ConversationTarget}}
	}
	switch action {
	case seam.GoalProgressAction:
		command.Progress = &seam.GoalProgress{StepUpdates: append([]seam.GoalStepUpdate(nil), p.StepUpdates...), Summary: p.Summary, EvidenceRefs: append([]seam.OpaqueID(nil), p.Evidence...), ReportedAt: time.Now().UTC()}
	case seam.GoalBlockAction:
		command.Blocker = &seam.GoalBlocker{Kind: p.BlockerKind, Cause: p.BlockerCause, Needs: p.BlockerNeeds}
	case seam.GoalComplete:
		command.Completion = &seam.GoalCompletion{Summary: p.Summary, EvidenceRefs: append([]seam.OpaqueID(nil), p.Evidence...)}
	}
	humanSource := exec.HumanSourceMessageID
	if exec.LatestHumanInput != nil {
		if latest := exec.LatestHumanInput(); latest != "" {
			humanSource = latest
		}
	}
	caller := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: principal, SourceConversationID: exec.ConversationTarget.ConversationID, SourceOperationID: exec.OperationID,
		SourceHumanMessageID: humanSource, DirectHumanRequest: humanSource != ""}
	if exec.GoalExecution != nil && exec.GoalExecution.WorkRole == "delegated" {
		caller.Actor = seam.GoalActorPrimaryAgent
	}
	if strings.TrimSpace(p.Action) == "" {
		return command, caller, errors.New("goal action is required")
	}
	return command, caller, nil
}
