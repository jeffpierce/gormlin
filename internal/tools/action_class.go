package tools

import (
	"encoding/json"
	"log/slog"
)

type ActionClassName string

const (
	ActionRead           ActionClassName = "read"
	ActionWorkspaceWrite ActionClassName = "workspace_write"
	ActionExternal       ActionClassName = "external"
)

type ActionKey struct{ Family, Action string }

// actionClassTable is the sole classification table for host tools. New or
// malformed pairs remain external until this table names them explicitly.
var actionClassTable = map[ActionKey]ActionClassName{
	{"introspect", "recent_actions"}: ActionRead, {"introspect", "recent_action_detail"}: ActionRead,
	{"fs", "read"}: ActionRead, {"fs", "list"}: ActionRead, {"fs", "search"}: ActionRead,
	{"fs", "write"}: ActionWorkspaceWrite, {"fs", "edit"}: ActionWorkspaceWrite,
	{"fs", "delete"}: ActionWorkspaceWrite, {"fs", "move"}: ActionWorkspaceWrite,
	{"browser", "read_page"}: ActionRead, {"browser", "read_accessibility_tree"}: ActionRead,
	{"browser", "audit_accessibility"}: ActionRead, {"browser", "measure_contrast"}: ActionRead,
	{"browser", "batch"}: ActionExternal, {"browser", "screenshot"}: ActionRead, {"browser", "list_tabs"}: ActionRead,
	{"browser", "navigate"}: ActionExternal, {"browser", "click_selector"}: ActionExternal,
	{"browser", "type_into_selector"}: ActionExternal, {"browser", "scroll"}: ActionExternal,
	{"browser", "new_tab"}: ActionExternal, {"browser", "back"}: ActionExternal,
	{"browser", "forward"}: ActionExternal, {"browser", "reload"}: ActionExternal,
	{"browser", "stop"}: ActionExternal, {"browser", "home"}: ActionExternal, {"browser", "switch_tab"}: ActionExternal,
	{"browser", "close_tab"}: ActionExternal, {"browser", "select_option"}: ActionExternal, {"browser", "evaluate"}: ActionExternal, {"browser", "handle_dialog"}: ActionExternal,
	{"browser", "webmcp_list"}: ActionRead, {"browser", "webmcp_sites"}: ActionRead, {"browser", "webmcp_call"}: ActionExternal,
	{"exec", "run"}: ActionExternal, {"computer_use", "start"}: ActionExternal, {"computer_use", "batch"}: ActionExternal,
	{"computer_use", "status"}: ActionExternal, {"computer_use", "stop"}: ActionExternal,
	{"computer_use", "windows"}: ActionExternal, {"computer_use", "inspect"}: ActionExternal,
	{"computer_use", "screenshot"}: ActionExternal, {"computer_use", "invoke"}: ActionExternal,
	{"computer_use", "set_value"}: ActionExternal, {"computer_use", "toggle"}: ActionExternal,
	{"computer_use", "select"}: ActionExternal, {"computer_use", "expand"}: ActionExternal,
	{"computer_use", "collapse"}: ActionExternal, {"computer_use", "scroll_into_view"}: ActionExternal,
	{"computer_use", "scroll"}: ActionExternal, {"computer_use", "focus"}: ActionExternal,
	{"computer_use", "activate"}: ActionExternal, {"computer_use", "window_rect"}: ActionExternal,
	{"computer_use", "window_minimize"}: ActionExternal, {"computer_use", "window_maximize"}: ActionExternal, {"computer_use", "window_restore"}: ActionExternal,
	{"computer_use", "window_move"}: ActionExternal, {"computer_use", "window_resize"}: ActionExternal, {"computer_use", "move"}: ActionExternal,
	{"computer_use", "click"}: ActionExternal, {"computer_use", "double_click"}: ActionExternal,
	{"computer_use", "right_click"}: ActionExternal, {"computer_use", "drag"}: ActionExternal,
	{"computer_use", "type_text"}: ActionExternal, {"computer_use", "key"}: ActionExternal,
	{"web_search", "search"}: ActionRead, {"browser", "fetch_page"}: ActionRead, {"introspect", "thinking"}: ActionRead, {"introspect", "logs"}: ActionRead,
	{"introspect", "list_models"}: ActionRead, {"introspect", "clock"}: ActionRead,
	{"introspect", "skill_list"}: ActionRead, {"introspect", "skill_load"}: ActionRead,
	{"plan", "propose"}: ActionRead,
	{"ask_user", "ask"}: ActionRead, {"permission", "ask"}: ActionRead, {"harness_screenshot", "capture"}: ActionRead,
	{"jobs", "spawn_status"}: ActionRead, {"spawn_agent", "spawn"}: ActionExternal, {"jobs", "spawn_cancel"}: ActionExternal,
	{"dag", "status"}: ActionRead, {"dag", "spec_submit"}: ActionExternal,
	{"dag", "merge_conflict_read"}: ActionExternal, {"dag", "merge_conflict_refresh"}: ActionExternal, {"dag", "merge_conflict_resolve"}: ActionExternal,
	{"dag", "cancel"}: ActionExternal, {"dag", "retry"}: ActionExternal, {"dag", "accept_anyway"}: ActionExternal, {"dag", "retry_at"}: ActionExternal, {"dag", "cancel_task"}: ActionExternal, {"dag", "stop_run"}: ActionExternal,
	// Answering a worker's hold is a ruling on someone else's task, like accept_anyway/retry_at/cancel_task.
	{"dag", "rule_hold"}:        ActionExternal,
	{"task_complete", "report"}: ActionExternal, {"dag", "log_suggested"}: ActionExternal, {"dag", "log_verdict"}: ActionExternal,
	{"notify", "send"}:   ActionExternal,
	{"dag", "task_hold"}: ActionExternal,
	{"jobs", "list"}:     ActionRead, {"jobs", "status"}: ActionRead, {"jobs", "output"}: ActionRead,
	{"jobs", "cancel"}:       ActionExternal,
	{"jobs", "held_results"}: ActionRead, {"jobs", "held_result_resolve"}: ActionExternal,
	{"jobs", "archive"}: ActionExternal, {"jobs", "unarchive"}: ActionExternal, {"jobs", "delete"}: ActionExternal, {"jobs", "archived"}: ActionRead, {"jobs", "archived_review"}: ActionRead,
	{"agents", "conversation_main"}: ActionRead, {"agents", "conversation_list"}: ActionRead, {"agents", "conversation_archived"}: ActionRead, {"agents", "conversation_archive"}: ActionExternal,
	{"agents", "conversation_unarchive"}: ActionExternal, {"agents", "conversation_delete"}: ActionExternal, {"agents", "conversation_set_model"}: ActionExternal, {"teams", "post"}: ActionExternal,
	{"mcp", "status"}: ActionRead, {"mcp", "list_tools"}: ActionRead, {"mcp", "read_result"}: ActionRead,
	{"mcp", "enable"}: ActionExternal, {"mcp", "disable"}: ActionExternal,
	{"mcp", "reconnect"}: ActionExternal, {"mcp", "call"}: ActionExternal,
	// Saved-server edits change configuration, like agents save/retire.
	{"mcp", "add"}: ActionExternal, {"mcp", "update"}: ActionExternal, {"mcp", "remove"}: ActionExternal,
	// Reading a server's own text is a read by the protocol; the operator's
	// rules for that server still govern it (toolperm.SubjectChain).
	{"mcp", "read_instructions"}: ActionRead, {"mcp", "list_prompts"}: ActionRead, {"mcp", "get_prompt"}: ActionRead,
	{"mcp", "list_resources"}: ActionRead, {"mcp", "list_resource_templates"}: ActionRead, {"mcp", "read_resource"}: ActionRead,
	{"dag", "review_show"}: ActionRead, {"dag", "review_publish"}: ActionExternal, {"dag", "run_artifacts_publish"}: ActionExternal,
	{"dag", "worker_inspect_native"}: ActionRead, {"dag", "worker_abandon_native"}: ActionExternal,
	{"dag", "worker_retry_native"}:       ActionExternal,
	{"introspect", "compact_controlled"}: ActionExternal, {"introspect", "compact_summarize"}: ActionExternal,
	{"jobs", "goal_read"}: ActionRead, {"jobs", "goal_create"}: ActionExternal, {"jobs", "goal_revise"}: ActionExternal,
	{"jobs", "goal_progress"}: ActionExternal, {"jobs", "goal_block"}: ActionExternal, {"jobs", "goal_complete"}: ActionExternal,
	{"jobs", "goal_pause"}: ActionExternal, {"jobs", "goal_stop"}: ActionExternal, {"jobs", "goal_resume"}: ActionExternal, {"jobs", "goal_tag"}: ActionExternal,
	// Moving a goal to another chat changes who continues it, like goal_pause/goal_resume.
	{"jobs", "goal_move"}:       ActionExternal,
	{"agents", "schedule_list"}: ActionRead, {"agents", "schedule_create"}: ActionExternal, {"agents", "schedule_update"}: ActionExternal,
	{"agents", "schedule_pause_all"}: ActionExternal, {"agents", "schedule_resume_all"}: ActionExternal, {"agents", "schedule_delete"}: ActionExternal,
	{"agents", "message_main"}: ActionExternal,
	// Reading an agent's sandbox is a read; changing it changes Security settings, like agents save/retire.
	{"agents", "sandbox_get"}: ActionRead, {"agents", "sandbox_set"}: ActionExternal,
	{"agents", "list"}: ActionRead, {"agents", "get"}: ActionRead, {"agents", "retired"}: ActionRead,
	{"agents", "save"}: ActionExternal, {"agents", "retire"}: ActionExternal, {"agents", "restore"}: ActionExternal,
	{"artifact", "create"}: ActionExternal, {"artifact", "update"}: ActionExternal, {"artifact", "get"}: ActionRead, {"artifact", "list"}: ActionRead,
	{"jobs", "worker_query"}: ActionRead, {"jobs", "worker_read"}: ActionRead,
	{"jobs", "worker_history"}: ActionRead, {"jobs", "worker_stop"}: ActionExternal,
	{"jobs", "worker_steer"}: ActionExternal, {"jobs", "worker_detach"}: ActionExternal,
	{"palace_memory", "query"}: ActionRead, {"palace_memory", "get"}: ActionRead,
	{"palace_memory", "databases"}: ActionRead, {"palace_memory", "save"}: ActionExternal,
	{"palace_memory", "delete"}: ActionExternal,
	{"palace_memory", "edit"}:   ActionExternal, {"palace_memory", "copy_forward"}: ActionExternal,
	{"palace_graph", "query"}: ActionRead, {"palace_graph", "context"}: ActionRead,
	{"palace_graph", "expand"}: ActionRead, {"palace_graph", "link"}: ActionExternal, {"palace_graph", "unlink"}: ActionExternal,
	{"palace_semantic", "search"}: ActionRead, {"palace_semantic", "embed"}: ActionExternal,
	{"palace_index", "status"}: ActionRead, {"palace_index", "coverage"}: ActionRead,
	{"palace_index", "start"}: ActionExternal, {"palace_index", "stop"}: ActionExternal, {"palace_index", "resume"}: ActionExternal,
	{"palace_crosslink", "query"}: ActionRead, {"palace_crosslink", "follow"}: ActionRead,
	{"palace_crosslink", "link"}: ActionExternal, {"palace_crosslink", "unlink"}: ActionExternal,
	{"palace_recall", "single"}: ActionRead, {"palace_recall", "many"}: ActionRead,
	{"palace_maintenance", "audit"}: ActionRead, {"palace_maintenance", "repair"}: ActionExternal,
	{"palace_similarity", "neighbors"}: ActionRead, {"palace_similarity", "stats"}: ActionRead,
	{"palace_backup", "backup"}:     ActionExternal,
	{"palace_citations", "forward"}: ActionRead, {"palace_citations", "backlinks"}: ActionRead,
	{"palace_citations", "stats"}: ActionRead, {"palace_citations", "drift"}: ActionRead,
	{"palace_citations", "dangling"}:  ActionRead,
	{"palace_citations", "repair"}:    ActionExternal,
	{"palace_bootstrap", "bootstrap"}: ActionRead,
}

// ActionClass returns the one declared class for a family/action pair. Unknown
// pairs are external by construction.
func ActionClass(family, action string) ActionClassName {
	if class, ok := actionClassTable[ActionKey{Family: family, Action: action}]; ok {
		return class
	}
	return ActionExternal
}

// UnclassifiedActions lists the family/action pairs def exposes that
// actionClassTable does not name; each would run under the external class.
func UnclassifiedActions(def ToolDefinition) []ActionKey {
	var out []ActionKey
	for _, pair := range definitionActionPairs(def) {
		if _, ok := actionClassTable[pair]; !ok {
			out = append(out, pair)
		}
	}
	return out
}

func warnUnclassifiedDefinition(def ToolDefinition, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	for _, pair := range UnclassifiedActions(def) {
		log.Warn("tool action class unclassified", "module", "tools", "effect", "the action runs under the external class", "family", pair.Family,
			"action", pair.Action, "default_class", ActionExternal)
	}
}

func definitionActionPairs(def ToolDefinition) []ActionKey {
	if def.Name == "palace" {
		return palaceDefinitionActionPairs(def.InputSchema)
	}
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	_ = json.Unmarshal(def.InputSchema, &schema)
	if actions := schema.Properties["action"].Enum; len(actions) > 0 {
		pairs := make([]ActionKey, 0, len(actions))
		for _, action := range actions {
			pairs = append(pairs, ActionKey{Family: def.Name, Action: action})
		}
		return pairs
	}
	if action, ok := implicitToolActions[def.Name]; ok {
		return []ActionKey{{Family: def.Name, Action: action}}
	}
	return []ActionKey{{Family: def.Name, Action: "invoke"}}
}

var implicitToolActions = map[string]string{
	"exec": "run", "web_search": "search", "ask_user": "ask", "permission": "ask",
	"plan": "propose", "teams": "post", "spawn_agent": "spawn", "notify": "send",
	"harness_screenshot": "capture", "task_complete": "report",
}

func palaceDefinitionActionPairs(raw json.RawMessage) []ActionKey {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(raw, &schema)
	var areas struct {
		Enum []string `json:"enum"`
	}
	_ = json.Unmarshal(schema.Properties["area"], &areas)
	var requests struct {
		AnyOf []json.RawMessage `json:"anyOf"`
	}
	_ = json.Unmarshal(schema.Properties["request"], &requests)
	if len(requests.AnyOf) == 0 && len(areas.Enum) == 1 {
		requests.AnyOf = []json.RawMessage{schema.Properties["request"]}
	}
	var pairs []ActionKey
	for i, area := range areas.Enum {
		if i >= len(requests.AnyOf) {
			break
		}
		var nested struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		}
		_ = json.Unmarshal(requests.AnyOf[i], &nested)
		for _, action := range nested.Properties["action"].Enum {
			pairs = append(pairs, ActionKey{Family: "palace_" + area, Action: action})
		}
	}
	return pairs
}
