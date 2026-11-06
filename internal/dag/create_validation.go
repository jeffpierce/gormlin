package dag

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateCreate(cmd seam.DAGCreateCommand) error {
	if cmd.Agent != nil && !validAgentSubmission(cmd.Agent) {
		return invalid("agent_caller", "The Jobs system submission caller is incomplete.")
	}
	if cmd.ParentRouteModel != nil && !validDAGRouteChoice(cmd.ParentRouteModel) {
		return invalid("parent_route_model", "DAG parent route-model choice is incomplete")
	}
	if cmd.ParentRouteModel != nil && cmd.ParentBindingID != "" {
		return invalid("parent_selection_ambiguous", "Choose either a legacy parent binding or a route-model coordinate.")
	}
	if !boundedDAGText(string(cmd.CommandID), 512) || cmd.CommandID == "" ||
		(cmd.Agent == nil && !boundedDAGText(string(cmd.AttachmentID), 512)) ||
		!boundedDAGText(string(cmd.ConversationID), 512) || cmd.ConversationID == "" ||
		!boundedDAGText(string(cmd.ExpectedHeadID), 512) || cmd.ExpectedHeadID == "" ||
		(cmd.ParentRouteModel == nil && (!boundedDAGText(string(cmd.ParentBindingID), 512) || cmd.ParentBindingID == "")) ||
		cmd.ExpectedGeneration < 0 || cmd.ExpectedConfigRevision > uint64(^uint64(0)>>1) {
		return invalid("identity", "DAG command and endpoint identities are incomplete")
	}
	if !utf8.ValidString(cmd.Definition.Title) || utf8.RuneCountInString(cmd.Definition.Title) > 200 {
		return invalid("title_bound", "DAG title exceeds its bound")
	}
	if len(cmd.Definition.Tasks) < 1 || len(cmd.Definition.Tasks) > maxTasks {
		return invalid("task_bound", "DAG task count is outside bounds")
	}
	seen := map[string]bool{}
	edges := 0
	for _, t := range cmd.Definition.Tasks {
		if t.RouteModel != nil && !validDAGRouteChoice(t.RouteModel) {
			return invalid("task_route_model", "DAG task route-model choice is incomplete")
		}
		if t.RouteModel != nil && t.ModelBindingID != "" {
			return invalid("task_selection_ambiguous", "Choose either a legacy task binding or a route-model coordinate.")
		}
		if t.Key == "" || len(t.Key) > 64 || !boundedDAGText(t.Key, 64) || seen[t.Key] {
			return invalid("task_key", "DAG task keys must be unique and bounded")
		}
		seen[t.Key] = true
		if !utf8.ValidString(t.Title) || utf8.RuneCountInString(t.Title) > 200 || t.StandingAgentID == "" || !boundedDAGText(string(t.StandingAgentID), 512) || ((t.RouteModel == nil) == (t.ModelBindingID == "")) || (t.ModelBindingID != "" && !boundedDAGText(string(t.ModelBindingID), 512)) || t.Instructions == "" || !utf8.ValidString(t.Instructions) || len(t.Instructions) > 64<<10 {
			return invalid("task_spec", "DAG task metadata is incomplete or oversized")
		}
		if t.Effort != "" && !seam.ValidReasoningEffort(t.Effort) {
			return invalid("task_effort", "DAG task effort is not a valid native effort token")
		}
		edges += len(t.DependsOn)
		if len(t.DependsOn) > maxTasks {
			return invalid("edge_bound", "DAG dependency list is oversized")
		}
		local := map[string]bool{}
		for _, d := range t.DependsOn {
			if !boundedDAGText(d, 64) || d == t.Key || local[d] {
				return invalid("edge_shape", "DAG self or duplicate edge")
			}
			local[d] = true
		}
	}
	if edges > 256 {
		return invalid("edge_bound", "DAG edge count exceeds its bound")
	}
	for _, t := range cmd.Definition.Tasks {
		for _, d := range t.DependsOn {
			if !seen[d] {
				return invalid("missing_dependency", "DAG dependency names an unknown task")
			}
		}
	}
	reviewed := map[string]bool{}
	for _, t := range cmd.Definition.Tasks {
		if t.Reviews == "" {
			continue
		}
		if t.Reviews == t.Key || !seen[t.Reviews] || !containsKey(t.DependsOn, t.Reviews) || reviewed[t.Reviews] {
			return invalid("reviews_shape", "A reviewer task must name one other task in the job it also depends_on, and each task has at most one reviewer.")
		}
		reviewed[t.Reviews] = true
	}
	if hasCycle(cmd.Definition) {
		return invalid("cycle", "DAG dependency graph contains a cycle")
	}
	b, err := json.Marshal(cmd)
	if err != nil || len(b) > 1<<20 {
		return invalid("command_bound", "DAG command exceeds its bound")
	}
	return nil
}
func containsKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

func boundedDAGText(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && len(value) <= limit
}

func hasCycle(d seam.DAGDefinition) bool {
	adj := map[string][]string{}
	for _, t := range d.Tasks {
		adj[t.Key] = t.DependsOn
	}
	seen := map[string]int{}
	var f func(string) bool
	f = func(k string) bool {
		if seen[k] == 1 {
			return true
		}
		if seen[k] == 2 {
			return false
		}
		seen[k] = 1
		for _, p := range adj[k] {
			if f(p) {
				return true
			}
		}
		seen[k] = 2
		return false
	}
	for _, t := range d.Tasks {
		if f(t.Key) {
			return true
		}
	}
	return false
}
