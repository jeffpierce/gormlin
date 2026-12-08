package goals

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// An agent-set goal may not name more than the agent's role grants and its
// conversation's access mode allows (project lead, 2026-11-22).
func TestAgentGoalAuthorityRefusesWiderThanAgent(t *testing.T) {
	defs := func() []tools.ToolDefinition {
		mk := func(name string, actions ...string) tools.ToolDefinition {
			raw, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"action": map[string]any{"type": "string", "enum": actions}}})
			return tools.ToolDefinition{Name: name, InputSchema: raw}
		}
		return []tools.ToolDefinition{mk("fs", "read", "write"), mk("computer_use", "click"), mk("dag", "status", "spec_submit"), mk("spawn_agent", "spawn")}
	}
	role, err := tools.ResolveAdmitted("agent:reader", []string{"fs.read", "dag", "spawn_agent"}, defs())
	if err != nil {
		t.Fatal(err)
	}
	exec := toolContext()
	exec.AcceptedOrigin.Kind = "local-gui"
	at := func(tier seam.PermissionTier, admitted *tools.AdmittedTools) tools.ExecutionContext {
		e := exec
		e.PermissionTier, e.Admitted = seam.ResolvedPermissionTier{Tier: tier}, admitted
		return e
	}
	project := at(seam.PermissionTierProject, role)
	project.PermissionTier.ConfigRevision = seam.ConfigRevisionInt(2)
	project.OperatorGrant = &seam.OperatorGrantSnapshot{
		PrincipalID: "operator", ConversationID: "parent", StandingAgentID: project.StandingAgentID,
		PermissionTier: project.PermissionTier, PermissionCeiling: seam.PermissionTierProject,
	}
	worker := at(seam.PermissionTierFull, nil)
	worker.AcceptedOrigin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "wake", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}}
	// A child-result wake running as the same agent id is still not an
	// interactive turn of its own conversation (gormlin_bugs:141).
	wake := at(seam.PermissionTierFull, nil)
	wake.AcceptedOrigin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "wake", Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind}}}
	for name, c := range map[string]struct {
		exec  tools.ExecutionContext
		perms []string
		cause string
	}{
		"dag worker":                      {worker, nil, "worker_cannot_set_goal"},
		"work wake":                       {wake, nil, "not_interactive_turn"},
		"plan mode":                       {at(seam.PermissionTierPlan, nil), nil, "plan_mode"},
		"outside role":                    {at(seam.PermissionTierFull, role), []string{"fs.write"}, "permission_outside_role"},
		"outside mode":                    {at(seam.PermissionTierProject, nil), []string{"computer_use"}, "permission_outside_access_mode"},
		"family without delegation grant": {at(seam.PermissionTierProject, role), []string{"dag"}, "permission_outside_access_mode"},
		"spawn without delegation grant":  {at(seam.PermissionTierProject, role), []string{"spawn_agent"}, "permission_outside_access_mode"},
		"family with delegation grant":    {project, []string{"dag", "spawn_agent"}, ""},
		"every tool":                      {at(seam.PermissionTierProject, nil), []string{"*"}, "permission_outside_role"},
		"free text":                       {at(seam.PermissionTierFull, nil), []string{"may do anything"}, "permission_not_a_tool"},
		"subset is allowed":               {at(seam.PermissionTierProject, role), []string{"fs.read", "dag.status"}, ""},
		"no permissions":                  {at(seam.PermissionTierProject, role), nil, ""},
	} {
		got, err := agentGoalAuthority(c.exec, defs, params{Action: "create", Permissions: c.perms})
		if c.cause == "" {
			if err != nil || got == nil || got.PermissionTier != c.exec.PermissionTier.Tier || got.StandingAgentID != "agent-1" {
				t.Fatalf("%s: want admitted with authority record, got %+v, %v", name, got, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), CodeGoalAgentAuthority+" ("+c.cause+")") {
			t.Fatalf("%s: want refusal %s, got %v", name, c.cause, err)
		}
	}
}
