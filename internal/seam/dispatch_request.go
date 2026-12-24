package seam

// DispatchRequest is everything an adapter is allowed to know.
type DispatchRequest struct {
	// ContextSummary is host-prepared historical data. Canonical transcript and
	// journal inputs remain unchanged; CurrentPromptInput and
	// CurrentPromptWorkingTurns project it once as conversation data. Adapters
	// must not promote it to system text.
	ContextSummary string
	// NativeThreadSeedPrepared says the message authority prepared this
	// request as the starting context of a new native-agent thread: the saved
	// summary (if any) is applied and History.Entries are the committed rows it
	// does not cover, sized to fit. A native adapter sends exactly that on a
	// new thread. A resumed thread already holds its history and sends neither.
	NativeThreadSeedPrepared bool `json:",omitempty"`
	// Purpose suppresses executable tools for context preparation requests.
	Purpose string
	// ContextSummaryRetry marks the single bounded retry after a summary
	// response reaches its output cap. Adapters use it to request thinking off
	// where the exact provider model supports an off form.
	ContextSummaryRetry bool `json:"-"`
	// ContextPreparationInstructions is the host-authored summarization task,
	// supplied only for context_compaction on the provider's instruction channel.
	// Historical source and previous summaries remain separate user-role data.
	ContextPreparationInstructions string `json:"-"`
	// ContextCheckpointFact contains only qualified host metadata, never summary text.
	ContextCheckpointFact *ContextCheckpointFact `json:"-"`
	// ContextPreparationNoEffect is a qualified empty-plan outcome, not a saved checkpoint.
	ContextPreparationNoEffect *ContextPreparationNoEffect `json:"-"`
	// RequestSettings is the authoritative captured plan when present. Legacy
	// fields below are compatibility projections of that same plan.
	RequestSettings *ModelRequestSettings
	// PermissionTier is the tier frozen at acceptance and used for every host
	// tool call in this turn.
	PermissionTier ResolvedPermissionTier
	// WorkspaceRoot is the immutable effective repository path captured at
	// message admission. Provider adapters pass it only where their protocol
	// supports a cwd coordinate.
	WorkspaceRoot string
	// AssignedWorktree names the checkout for a worker, including inbox
	// turns whose triggering command has no grant. It conveys no permission.
	AssignedWorktree string `json:"-"`
	// ProjectReadBoundary is the read policy for a Project-mode native turn.
	ProjectReadBoundary *ProjectReadBoundary `json:"-"`
	// Command is the accepted command. Its identity coordinates are read-only
	// to the adapter.
	Command SendCommand
	// History is the host-loaded completed durable transcript at the accepted
	// head/generation, revalidated immediately before dispatch. Its separate
	// host-origin Recovery field describes settled non-completed observations
	// without converting them into completed Entries. It excludes the current
	// Input and stays unchanged during tool redispatch. Adapters read it
	// without mutation; no frontend-provided history is accepted.
	// WorkingTurns preserves role/order across ordinary tool and correction requests.
	WorkingTurns *WorkingTurnSequence
	// GoalInstructions is host-authored from the immutable accepted goal
	// snapshot. Inbox text and tool JSON cannot supply or replace it.
	GoalInstructions string `json:"-"`
	// SkillsIndex is the host-built name and description list of the skills
	// captured for this operation; bodies stay on demand through the skill tool.
	SkillsIndex string `json:"-"`
	// RelatedGoalContext is a host-read informational projection for the exact
	// accepted conversation. It grants no execution or lifecycle authority.
	RelatedGoalContext []GoalReferenceContext `json:"-"`
	// HostGoalControlEvents are canonical host lifecycle facts for this turn;
	// History retains their original operation scope on detached replay only.
	HostGoalControlEvents  []GoalControlEvent              `json:"-"`
	HostGoalControlHistory map[OpaqueID][]GoalControlEvent `json:"-"`
	History                Transcript
	// Keyframe is host-origin metadata for this accepted user turn. Once sent,
	// the host preserves its exact bytes on every redispatch.
	Keyframe string `json:"-"`
	// HostPromptAppends are host-origin additions after an already-sent frame.
	// Their sequence coordinate keeps them after the retained working prefix.
	HostPromptAppends []HostPromptAppend `json:"-"`
	Continuation      *ContinuationControl
	// LiveControl is optional; nil means no host-authorized live registration.
	LiveControl     *ProviderLiveControlHooks
	UsageObserver   UsageObserver
	HostTools       *HostToolControl
	AgentDefinition *StandingAgentDefinition
	// ReasoningEffort is read from durable General settings at admission.
	// Explicit native settings remain explicit even with unknown/false support;
	// the provider reports incompatibility. Provider default projects as empty.
	ReasoningEffort string
	// MaxTokens and Temperature are captured for this admission. Each adapter
	// applies only the fields its route contract supports.
	MaxTokens   int64
	Temperature *float64
	// Binding is the resolved coordinate from the embedded catalog, including
	// the explicit vendor model. An adapter never re-resolves a binding.
	Binding BindingCoordinate
	// RouteModel is populated only for v2 sends. Binding remains a compatibility
	// projection with an empty ModelBindingID; this field is the authority.
	RouteModel *RouteModelCoordinate
	// Credential is the already-resolved handle for exactly this account and
	// route. An adapter never reads an ambient environment credential.
	Credential CredentialHandle
	// StreamID is the stream identity for this operation generation; the
	// adapter stamps it on every event it emits.
	StreamID OpaqueID
	// ContextBudget is the window context preparation budgeted this request
	// against (dispatch_context_budget.go); nil when it was not budgeted.
	ContextBudget *DispatchContextBudget `json:"-"`
	// ModelMedia stores images the model produces (generated_media.go). Nil
	// means this dispatch cannot keep model-output media; an adapter then
	// records a named failure instead of dropping the image.
	ModelMedia ModelMediaStore `json:"-"`
	// OutputMediaInstructions is host-authored truth about whether this model
	// can make images here and, if not, what the operator can do. It rides
	// HostContextInstructions; empty for context preparation and native routes.
	OutputMediaInstructions string `json:"-"`
}

// HostPromptAppend is detached metadata inserted after one immutable working
// turn sequence boundary. It is never part of accepted user input.
type HostPromptAppend struct {
	// The sent text, not a later reconstruction of delivery or command receipts,
	// owns these events. Additional events can join at later tool boundaries.
	GoalControlCount  int    `json:"goal_control_count,omitempty"`
	RelatedGoalDigest string `json:"related_goal_digest,omitempty"`
	// GoalPrompt marks the accepted goal's own block, or the line that ends a
	// marked one. Rows saved before the mark lack it and count as other text.
	GoalPrompt bool `json:"goal_prompt,omitempty"`
	// ToolMemory marks Palace memories sent with a tool result. They leave the
	// prompt with that result when a summary covers it (LiveHostPromptAppends).
	ToolMemory    bool `json:"tool_memory,omitempty"`
	AfterSequence uint64
	Text          string
}
