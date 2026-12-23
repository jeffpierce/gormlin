package seam

// SchemaStateChanged is the one host-to-page push that says a polled read's state moved. It
// replaces page timers: a topic's owner calls StateChangeSink.Changed after its commit and the
// page reads the topic once. Every push carries a revision only; it never carries a delta, so any
// push that arrives leaves the page able to become current with one read.
const SchemaStateChanged = "gormlin.state.changed.v1"

// StateTopic names one pushed read. This is the one list of topics; the TypeScript view is
// generated from it (tools/wiregen, surface stateChanged).
type StateTopic string

const (
	StateTopicConversationFrames      StateTopic = "conversation.frames"
	StateTopicConversationNotices     StateTopic = "conversation.notices"
	StateTopicConversationModelChoice StateTopic = "conversation.model_choice"
	StateTopicConversationInbox       StateTopic = "conversation.inbox"
	StateTopicAskUserPending          StateTopic = "ask_user.pending"
	StateTopicAlerts                  StateTopic = "alerts"
	StateTopicJobs                    StateTopic = "jobs"
	StateTopicDAG                     StateTopic = "dag"
	StateTopicWebMCP                  StateTopic = "webmcp"
	StateTopicGlobalWork              StateTopic = "global_work"
	// StateTopicConversationActivity says something was written to a conversation (a transcript line or a journal frame).
	// Views derived from that conversation (context status, plan state, an answer's delivery) re-read on it.
	StateTopicConversationActivity StateTopic = "conversation.activity"
	StateTopicHeartbeat            StateTopic = "heartbeat"
	StateTopicComputerUse          StateTopic = "computer_use"
	StateTopicSecureBrowsing       StateTopic = "secure_browsing"
	// StateTopicWorkspacePicker says a native folder picker closed. Its scope is the picker's command id.
	StateTopicWorkspacePicker StateTopic = "workspace_picker"
	// StateTopicPalaceIndex says an index run of one Palace database moved. Its scope is the database name.
	StateTopicPalaceIndex  StateTopic = "palace.index"
	StateTopicCodexInstall StateTopic = "codex.install"
	// StateTopicLocalModels says a local model operation (a pull, an Ollama install or embedding setup) moved. Its
	// scope is the operation id.
	StateTopicLocalModels StateTopic = "onboarding.local"
	// StateTopicImageImport says an image import left the processing state. Its scope is the upload id.
	StateTopicImageImport     StateTopic = "image.import"
	StateTopicDiagnostics     StateTopic = "diagnostics"
	StateTopicCaptureRefusals StateTopic = "child_capture_refusals"
	StateTopicConfig          StateTopic = "config"
	StateTopicProviderProbe   StateTopic = "provider.probe"
	StateTopicUsage           StateTopic = "usage"
	// StateTopicRoutingAuto says the decision model's status on the local Ollama moved (ready, a download ended, what
	// Ollama holds). The Chat menu's Auto rows and Admin's Auto setup row read it again.
	StateTopicRoutingAuto StateTopic = "routing.auto"
	// StateTopicReview says a run's review rows moved (a change published, its state, a landing or revert started or
	// settled, an action recorded). Its scope is the run id.
	StateTopicReview StateTopic = "review"
	// StateTopicReviewShown says an agent put a change in the What changes pane: a commit range to read, or a change
	// it proposed from its conversation. Global scope. The page asks which (review query "shown") and opens it.
	StateTopicReviewShown StateTopic = "review.shown"
	// StateTopicMS365 says the Microsoft 365 sign-in settled (signed in, failed or cancelled).
	StateTopicMS365 StateTopic = "ms365"
	// StateTopicPalaceSimilarity says a Memory Bank similarity calculation moved. Its scope is the operation id.
	StateTopicPalaceSimilarity StateTopic = "palace.similarity"
	// StateTopicConversationCatalog says the conversation list moved: a conversation was created (by a person, a
	// rollover, a work dispatch or Discord), renamed, archived, unarchived, deleted or moved workspace. A tab's pin
	// or mute is not in it: it is the window's own saved tab state (conversation/presentation_store.go) and no list
	// or other surface reads it by topic.
	// Global scope. The sidebar list re-reads on it.
	StateTopicConversationCatalog StateTopic = "conversation.catalog"
	// StateTopicMCPStatus says an MCP server's runtime state moved (connecting, ready, failed, its tools or
	// subscriptions). Global scope. The MCP settings and server choices re-read on it.
	StateTopicMCPStatus StateTopic = "mcp.status"
	// StateTopicTeams says the Teams view's state moved (a message arrived, a delivery settled). Global scope.
	StateTopicTeams StateTopic = "teams"
)

// StateScopeGlobal is the scope of a topic that has one state for the whole host.
const StateScopeGlobal = ""

// StateChanged is the push body. Scope is the topic's owner key (a conversation id for the
// conversation topics). Sequence increases by one for every push of a (topic, scope), so the
// page can see that it missed one; Revision is the owner's own marker for the state (0 when the
// owner has none).
type StateChanged struct {
	Topic    StateTopic `json:"topic"`
	Scope    string     `json:"scope"`
	Revision int64      `json:"revision"`
	Sequence int64      `json:"sequence"`
}

// StateChangeSink receives "this topic moved" from the code that owns the state. Changed never
// blocks and never fails the owner's commit path.
type StateChangeSink interface {
	Changed(topic StateTopic, scope string, revision int64)
}
