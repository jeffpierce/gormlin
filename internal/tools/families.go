package tools

// The provider-visible families folded from separate tools (DESIGN 6.7). Each
// spec is the one place a family's name and framing text are written; members
// mount into it from the wiring site that owns their dependencies. fs, palace,
// exec, computer_use, notify, web_search, teams and mcp are registered whole.
var (
	// DAGFamily carries the Jobs-system verbs: submit, status, cancel, the
	// worker's hold/report verbs, review and artifact publication, and native
	// worker recovery.
	DAGFamily = FamilySpec{Name: "dag", Intro: "The Jobs system and its workers. One action per call; each action names the fields it takes."}
	// JobsFamily carries retained background commands, job files, goals,
	// spawned-agent status and worker control.
	JobsFamily = FamilySpec{Name: "jobs", Intro: "Retained jobs and the workers behind them. One action per call; each action names the fields it takes."}
	// AgentsFamily carries the standing-agent roster, its schedules and the
	// agent's saved conversations.
	AgentsFamily = FamilySpec{Name: "agents", Intro: "Standing agents: the roster, each agent's recurring schedules and its saved conversations. One action per call."}
	// IntrospectFamily carries the agent's inspection of its own runtime.
	IntrospectFamily = FamilySpec{Name: "introspect", Intro: "Inspect Gormlin's local runtime and your own conversation: reasoning history, logs, recent tool calls, model inventory, skills and context compaction. One action per call."}
	// BrowserFamily carries the operator's browser plus the headless page fetch
	// and the tools pages register for agents (WebMCP).
	BrowserFamily = FamilySpec{Name: "browser", Intro: ""}
	// SpawnAgentFamily is the atomic spawn definition.
	SpawnAgentFamily = FamilySpec{Name: "spawn_agent", Atomic: true, Action: "spawn"}
)
