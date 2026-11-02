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
	{"actionlog", "list"}: ActionRead, {"actionlog", "detail"}: ActionRead,
	{"recent_actions", "list"}: ActionRead, {"recent_actions", "detail"}: ActionRead,
	{"fs", "read"}: ActionRead, {"fs", "list"}: ActionRead, {"fs", "search"}: ActionRead,
	{"fs", "write"}: ActionWorkspaceWrite, {"fs", "edit"}: ActionWorkspaceWrite,
	{"fs", "delete"}: ActionWorkspaceWrite, {"fs", "move"}: ActionWorkspaceWrite,
	{"browser", "read_page"}: ActionRead, {"browser", "read_accessibility_tree"}: ActionRead,
	{"browser", "audit_accessibility"}: ActionRead, {"browser", "measure_contrast"}: ActionRead,
	{"browser", "screenshot"}: ActionRead, {"browser", "list_tabs"}: ActionRead,
	{"browser", "navigate"}: ActionExternal, {"browser", "click_selector"}: ActionExternal,
	{"browser", "type_into_selector"}: ActionExternal, {"browser", "scroll"}: ActionExternal,
	{"browser", "new_tab"}: ActionExternal, {"browser", "back"}: ActionExternal,
	{"browser", "forward"}: ActionExternal, {"browser", "reload"}: ActionExternal,
	{"browser", "stop"}: ActionExternal, {"browser", "home"}: ActionExternal, {"browser", "switch_tab"}: ActionExternal,
	{"browser", "close_tab"}: ActionExternal, {"browser", "select_option"}: ActionExternal, {"browser", "evaluate"}: ActionExternal,
	{"webmcp", "list"}: ActionRead, {"webmcp", "sites"}: ActionRead, {"webmcp", "call"}: ActionExternal,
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
	{"web_search", "search"}: ActionRead, {"web_fetch", "fetch"}: ActionRead, {"introspect", "thinking"}: ActionRead, {"introspect", "logs"}: ActionRead,
	{"provider_models", "list"}: ActionRead, {"clock", "now"}: ActionRead,
	{"skill", "list"}: ActionRead, {"skill", "load"}: ActionRead,
	{"plan", "propose"}: ActionRead, {"todo", "update"}: ActionRead,
	{"ask_user", "ask"}: ActionRead, {"permission", "ask"}: ActionRead, {"harness_screenshot", "capture"}: ActionRead,
	{"subagent", "status"}: ActionRead, {"subagent", "spawn"}: ActionExternal, {"subagent", "cancel"}: ActionExternal,
	{"dag", "status"}: ActionRead, {"dag", "spec_submit"}: ActionExternal,
	{"dag", "cancel"}: ActionExternal, {"dag", "retry"}: ActionExternal, {"dag", "stop_run"}: ActionExternal,
	{"dag", "log_completed"}: ActionExternal, {"dag", "log_suggested"}: ActionExternal,
	{"dag_hold", "hold"}: ActionExternal,
	{"jobs", "list"}:     ActionRead, {"jobs", "status"}: ActionRead, {"jobs", "output"}: ActionRead,
	{"jobs", "cancel"}:  ActionExternal,
	{"jobs", "archive"}: ActionExternal, {"jobs", "unarchive"}: ActionExternal, {"jobs", "delete"}: ActionExternal, {"jobs", "archived"}: ActionRead,
	{"conversations", "list"}: ActionRead, {"conversations", "archived"}: ActionRead, {"conversations", "archive"}: ActionExternal,
	{"conversations", "unarchive"}: ActionExternal, {"conversations", "delete"}: ActionExternal, {"teams", "post"}: ActionExternal,
	{"mcp", "status"}: ActionRead, {"mcp", "list_tools"}: ActionRead, {"mcp", "read_result"}: ActionRead,
	{"mcp", "enable"}: ActionExternal, {"mcp", "disable"}: ActionExternal,
	{"mcp", "reconnect"}: ActionExternal, {"mcp", "call"}: ActionExternal,
	{"review", "publish"}: ActionExternal, {"run_artifacts", "publish"}: ActionExternal,
	{"worker_recovery", "inspect_native"}: ActionRead, {"worker_recovery", "abandon_native"}: ActionExternal,
	{"worker_recovery", "retry_native"}: ActionExternal,
	{"context_compact", "controlled"}:   ActionExternal, {"context_compact", "summarize"}: ActionExternal,
	{"goals", "read"}: ActionRead, {"goals", "create"}: ActionExternal, {"goals", "revise"}: ActionExternal,
	{"goals", "progress"}: ActionExternal, {"goals", "block"}: ActionExternal, {"goals", "complete"}: ActionExternal,
	{"goals", "pause"}: ActionExternal, {"goals", "stop"}: ActionExternal, {"goals", "resume"}: ActionExternal,
	{"schedule", "list"}: ActionRead, {"schedule", "create"}: ActionExternal, {"schedule", "update"}: ActionExternal,
	{"schedule", "pause_all"}: ActionExternal, {"schedule", "resume_all"}: ActionExternal,
	{"standing_agent", "list"}: ActionRead, {"standing_agent", "get"}: ActionRead, {"standing_agent", "retired"}: ActionRead,
	{"standing_agent", "save"}: ActionExternal, {"standing_agent", "retire"}: ActionExternal, {"standing_agent", "restore"}: ActionExternal,
	{"worker_control", "query"}: ActionRead, {"worker_control", "read"}: ActionRead,
	{"worker_control", "history"}: ActionRead, {"worker_control", "stop"}: ActionExternal,
	{"worker_control", "steer"}: ActionExternal, {"worker_control", "detach"}: ActionExternal,
	{"palace_memory", "query"}: ActionRead, {"palace_memory", "get"}: ActionRead,
	{"palace_memory", "databases"}: ActionRead, {"palace_memory", "save"}: ActionExternal,
	{"palace_memory", "delete"}: ActionExternal,
	{"palace_graph", "query"}:   ActionRead, {"palace_graph", "context"}: ActionRead,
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

func warnUnclassifiedDefinition(def ToolDefinition, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	for _, pair := range definitionActionPairs(def) {
		if _, ok := actionClassTable[pair]; !ok {
			log.Warn("tool action class unclassified", "module", "tools", "family", pair.Family,
				"action", pair.Action, "default_class", ActionExternal)
		}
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
	"clock": "now", "exec": "run", "web_search": "search", "web_fetch": "fetch", "ask_user": "ask", "permission": "ask",
	"plan": "propose", "todo": "update", "teams": "post",
	"harness_screenshot": "capture", "dag_hold": "hold",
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
