package message

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyRequestState is an allowlist of provider DATA needed at a denied
// boundary. Runtime callbacks, credentials, standing/role/persona bodies and
// host instruction strings deliberately have no field in this representation.
// Binding, workspace and accepted identities come from the original dispatch.
type policyRequestState struct {
	Input      seam.Content     `json:"input"`
	InboxBatch []seam.InboxItem `json:"inbox_batch,omitempty"`
	History    seam.Transcript  `json:"history"`
	// Transcript.Recovery is excluded from the ordinary wire. Retain this
	// host-observed status explicitly in the private continuation projection.
	Recovery       *seam.HarnessRecovery     `json:"recovery,omitempty"`
	WorkingTurns   *seam.WorkingTurnSequence `json:"working_turns,omitempty"`
	ContextSummary string                    `json:"context_summary,omitempty"`
	// NativeThreadSeedPrepared keeps a prepared new native thread's starting
	// context marked as prepared, so the restored request is sent as it is.
	NativeThreadSeedPrepared bool                    `json:"native_thread_seed_prepared,omitempty"`
	Keyframe                 string                  `json:"keyframe,omitempty"`
	HostPromptAppends        []seam.HostPromptAppend `json:"host_prompt_appends,omitempty"`
	// These are typed host outcomes for the frozen provider view, not instruction
	// strings or claims copied from transcript content. Nil stays wire-compatible
	// with checkpoints captured before outcome metadata was retained.
	ContextCheckpointFact      *seam.ContextCheckpointFact         `json:"context_checkpoint_fact,omitempty"`
	ContextPreparationNoEffect *seam.ContextPreparationNoEffect    `json:"context_preparation_no_effect,omitempty"`
	Purpose                    string                              `json:"purpose,omitempty"`
	ContextSummaryRetry        bool                                `json:"context_summary_retry,omitempty"`
	RequestSettings            *seam.ModelRequestSettings          `json:"request_settings,omitempty"`
	MaxTokens                  int64                               `json:"max_tokens"`
	Temperature                *float64                            `json:"temperature,omitempty"`
	ReasoningEffort            string                              `json:"reasoning_effort,omitempty"`
	Continuation               *seam.ContinuationDecision          `json:"continuation,omitempty"`
	InstructionRefs            seam.NativeStandingInstructionState `json:"native_instruction_refs,omitzero"`
}

func capturePolicyRequest(req seam.DispatchRequest) policyRequestState {
	state := policyRequestState{Input: req.Command.Input, InboxBatch: req.Command.InboxBatch,
		History: req.History, Recovery: req.History.Recovery, WorkingTurns: req.WorkingTurns, ContextSummary: req.ContextSummary,
		NativeThreadSeedPrepared: req.NativeThreadSeedPrepared,
		Keyframe:                 req.Keyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), req.HostPromptAppends...),
		ContextCheckpointFact: req.ContextCheckpointFact, ContextPreparationNoEffect: req.ContextPreparationNoEffect,
		Purpose: req.Purpose, ContextSummaryRetry: req.ContextSummaryRetry,
		RequestSettings: req.RequestSettings, MaxTokens: req.MaxTokens,
		Temperature: req.Temperature, ReasoningEffort: req.ReasoningEffort}
	if req.Continuation != nil {
		decision := req.Continuation.Decision
		state.Continuation = &decision
		state.InstructionRefs = req.Continuation.StandingInstructions
	}
	return state
}

// policySummaryCursor records the unfinished summary workflow, not a completed
// ContextCheckpoint. Completed attempts remain references; source text and the
// rolling summary are conversation data. Coverage/digest must be requalified
// against the retained parent, accepted history and canonical working revision.
type policySummaryCursor struct {
	ParentCheckpointID      seam.OpaqueID                `json:"parent_checkpoint_id,omitempty"`
	SourceDigest            string                       `json:"source_digest"`
	SourceView              string                       `json:"source_view,omitempty"`
	PreparedSourceDigest    string                       `json:"prepared_source_digest,omitempty"`
	CoveredGeneration       int                          `json:"covered_generation"`
	CoveredWorkingSequence  uint64                       `json:"covered_working_sequence"`
	SummarizedTurns         []seam.ContextSummarizedTurn `json:"summarized_turns"`
	WindowTokens            int64                        `json:"window_tokens"`
	BudgetVersion           string                       `json:"budget_version,omitempty"`
	ProviderWindowTokens    int64                        `json:"provider_window_tokens,omitempty"`
	PreparationWindowTokens int64                        `json:"preparation_window_tokens,omitempty"`
	KeepTailTokens          int64                        `json:"keep_tail_tokens,omitempty"`
	FinalFitLimitTokens     int64                        `json:"final_fit_limit_tokens,omitempty"`
	EstimateScale           float64                      `json:"estimate_scale,omitempty"`
	RecoveryBound           bool                         `json:"recovery_bound,omitempty"`
	OutputTokens            int64                        `json:"output_tokens"`
	PendingOutputTokens     int64                        `json:"pending_output_tokens,omitempty"`
	RetryPending            bool                         `json:"retry_pending,omitempty"`
	EstimatedTokensBefore   int64                        `json:"estimated_tokens_before"`
	ModelWindow             *seam.UsageModelWindow       `json:"model_window,omitempty"`
	SourceOffset            int                          `json:"source_offset"`
	PendingSourceBytes      int                          `json:"pending_source_bytes"`
	ChunkIndex              int                          `json:"chunk_index"`
	RollingSummary          string                       `json:"rolling_summary"`
	CompletedAttemptIDs     []seam.OpaqueID              `json:"completed_attempt_ids"`
	PendingRequestDigest    string                       `json:"pending_request_digest"`
	Manual                  bool                         `json:"manual"`

	// A retained source with no historical control blocks can be rebuilt
	// without reopening that history, even if it has become readable since.
	WithoutGoalControlHistory bool `json:"without_goal_control_history,omitempty"`

	// PendingInstructionVersion names the instruction the retained pending
	// request used. "" means the full instruction for the source view (every
	// cursor parked before this field existed, and any full-instruction request);
	// contextbrief.CompactVersion means the compact instruction, with or without
	// RetryPending: a compact request after a sent request capped is a retry, one
	// sent because the full instruction could not frame the chunk is that chunk's
	// first attempt, and its one larger-reserve retry is a retry again. Whether
	// the pending chunk is attributed-v2 is NOT stored separately: SourceView
	// already carries it, so resume/qualify key off plan.SourceView. Read it
	// through pendingInstruction().
	PendingInstructionVersion string `json:"pending_instruction_version,omitempty"`

	// PendingDigestVersion names how PendingRequestDigest was computed. "" is the
	// legacy digest (every cursor parked before this field existed); it keeps
	// validating exactly as before. PendingDigestV2 also covers the summary
	// instruction the pending request carried. New parks set PendingDigestV2.
	PendingDigestVersion string `json:"pending_digest_version,omitempty"`
}

// pendingInstruction reports which instruction rebuilds the retained pending
// request. "" is the full instruction (compact=false, known=true);
// contextbrief.CompactVersion is the compact retry instruction (compact=true,
// known=true); any other value is known=false and callers must refuse the
// cursor with a typed cause rather than treat it as full.
func (cursor policySummaryCursor) pendingInstruction() (compact, known bool) {
	switch cursor.PendingInstructionVersion {
	case "":
		return false, true
	case contextbrief.CompactVersion:
		return true, true
	}
	return false, false
}

// PendingDigestV2 is the PendingDigestVersion new parks record. Its digest is
// SHA-256 over a versioned envelope holding the captured request (the same
// bytes the legacy digest covers) AND the SHA-256 of the summary instruction
// text the request actually carries (DispatchRequest.ContextPreparationInstructions,
// which the allowlisted capture omits). Swapping full for compact, or any
// other instruction text, therefore changes the digest. The instruction hash
// is taken over the raw text, so a prompt SummaryInstructionReceipt does not
// know is still bound.
const PendingDigestV2 = "pending-v2"

// PendingRequestDigest returns the pending-request digest for a digest
// version. version "" is the legacy digest: SHA-256 of the JSON of the
// captured request, byte-for-byte what cursors parked before PendingDigestV2
// stored. PendingDigestV2 is the instruction-bound digest. Any other version
// is an error: callers must refuse that cursor with a typed cause, not fall
// back to the legacy digest. Hex-encode the result for
// policySummaryCursor.PendingRequestDigest.
func PendingRequestDigest(version string, req seam.DispatchRequest) ([sha256.Size]byte, error) {
	raw, err := json.Marshal(capturePolicyRequest(req))
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	switch version {
	case "":
		return sha256.Sum256(raw), nil
	case PendingDigestV2:
		instruction := sha256.Sum256([]byte(req.ContextPreparationInstructions))
		envelope, err := json.Marshal(struct {
			Digest            string          `json:"digest"`
			Request           json.RawMessage `json:"request"`
			InstructionSHA256 string          `json:"instruction_sha256"`
		}{PendingDigestV2, raw, hex.EncodeToString(instruction[:])})
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		return sha256.Sum256(envelope), nil
	}
	return [sha256.Size]byte{}, errors.New("message: unknown pending request digest version " + version)
}

// pendingRequestMatches reports whether req is the request this cursor parked,
// using the digest version the cursor names ("" = legacy). An unknown version
// or an undecodable stored digest never matches.
func (cursor policySummaryCursor) pendingRequestMatches(req seam.DispatchRequest) bool {
	want, err := PendingRequestDigest(cursor.PendingDigestVersion, req)
	if err != nil {
		return false
	}
	actual, err := hex.DecodeString(cursor.PendingRequestDigest)
	return err == nil && len(actual) == sha256.Size && string(actual) == string(want[:])
}

func (cursor policySummaryCursor) pendingOutputTokens() int64 {
	if cursor.PendingOutputTokens > 0 {
		return cursor.PendingOutputTokens
	}
	return cursor.OutputTokens
}

type policyStreamState struct {
	StreamID     seam.OpaqueID       `json:"stream_id"`
	NextSequence int64               `json:"next_sequence"`
	Accumulated  []seam.ContentBlock `json:"accumulated,omitempty"`
}

type policyCheckpointState struct {
	DispatchStartedAt          *time.Time                    `json:"dispatch_started_at,omitempty"`
	Pending                    policyRequestState            `json:"pending"`
	Canonical                  policyRequestState            `json:"canonical"`
	Outer                      *policyRequestState           `json:"outer,omitempty"`
	Summary                    *policySummaryCursor          `json:"summary,omitempty"`
	Stream                     policyStreamState             `json:"stream"`
	ResponseParts              []seam.ContentBlock           `json:"response_parts,omitempty"`
	UsageAttemptIDs            []seam.OpaqueID               `json:"usage_attempt_ids"`
	InboxStartItems            []seam.OpaqueID               `json:"inbox_start_items,omitempty"`
	InboxBoundaryItems         []seam.OpaqueID               `json:"inbox_boundary_items,omitempty"`
	InboxBoundaryHumanInput    seam.OpaqueID                 `json:"inbox_boundary_human_input,omitempty"`
	LatestHumanInput           seam.OpaqueID                 `json:"latest_human_input,omitempty"`
	FinalWorkingStart          uint64                        `json:"final_working_start"`
	PossibleProviderEffect     bool                          `json:"possible_provider_effect"`
	ForceContextSummary        bool                          `json:"force_context_summary"`
	PalaceContext              string                        `json:"palace_context,omitempty"`
	HostDefinitionsDigest      string                        `json:"host_definitions_digest"`
	SkillCatalogDigest         string                        `json:"skill_catalog_digest,omitempty"`
	LastActual                 *policyRuntimeSelection       `json:"last_actual,omitempty"`
	GoalExecution              *seam.GoalExecutionSnapshot   `json:"goal_execution,omitempty"`
	GoalControlEvents          []seam.GoalControlEvent       `json:"goal_control_events,omitempty"`
	RelatedGoalContext         []seam.GoalReferenceContext   `json:"related_goal_context,omitempty"`
	RelatedGoalContextRead     bool                          `json:"related_goal_context_read"`
	RelatedGoalContextAppended bool                          `json:"related_goal_context_appended,omitempty"`
	NativeRefresh              *seam.NativeCatalogRefreshRef `json:"native_refresh,omitempty"`
	ContextCompactionTrigger   string                        `json:"context_compaction_trigger,omitempty"`
}

// makePolicyParkPreparation is not yet a dispatch/resume path. The caller owns
// the worker state and must supply the actual phase, stream and summary cursor.
// Marshaling this typed allowlist detaches it before usage opens its writer.
func makePolicyParkPreparation(job *dispatchJob, attemptID seam.OpaqueID, state policyCheckpointState) (seam.PolicyParkPreparation, error) {
	var out seam.PolicyParkPreparation
	if job == nil || job.op == nil || attemptID == "" || state.Stream.StreamID == "" || state.Stream.NextSequence < 0 {
		return out, errors.New("message: exact policy continuation identity is incomplete")
	}
	phase := "dispatch"
	if state.Pending.Purpose == "context_compaction" {
		phase = "context_compaction"
		if state.Summary == nil || state.Outer == nil || state.Summary.PendingRequestDigest == "" {
			return out, errors.New("message: pending summary is missing its outer continuation")
		}
	} else if state.Pending.Purpose != "" || state.Summary != nil {
		return out, errors.New("message: policy continuation phase is inconsistent")
	}
	state.UsageAttemptIDs = append(append([]seam.OpaqueID(nil), job.usageAttemptIDs...), attemptID)
	state.InboxStartItems = append([]seam.OpaqueID(nil), job.op.inboxStartItems...)
	state.InboxBoundaryItems = append([]seam.OpaqueID(nil), job.inboxBoundaryItems...)
	state.InboxBoundaryHumanInput = job.inboxBoundaryHumanInput
	state.LatestHumanInput = job.latestHumanInputID()
	state.FinalWorkingStart, state.PossibleProviderEffect = job.finalWorkingStart, job.possibleProviderEffect
	state.DispatchStartedAt = job.dispatchStartedAt
	state.LastActual = job.policyLastEffect
	state.GoalExecution, state.GoalControlEvents = job.op.goalExecution, job.op.goalControlEvents
	state.RelatedGoalContext, state.RelatedGoalContextRead = job.op.relatedGoalContext, job.op.relatedGoalContextRead
	state.NativeRefresh = job.nativeRefresh
	state.ContextCompactionTrigger = job.op.contextCompactionTrigger
	if job.keyframe != nil {
		state.PalaceContext = job.keyframe.context
		state.RelatedGoalContextAppended = job.keyframe.relatedGoalContextAppended
	}
	if job.skills != nil {
		state.SkillCatalogDigest = job.skills.Digest
	}
	definitions, err := json.Marshal(job.hostDefinitions)
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(definitions)
	state.HostDefinitionsDigest = hex.EncodeToString(digest[:])
	raw, err := json.Marshal(state)
	if err != nil {
		return out, err
	}
	var revision uint64
	if job.working != nil {
		revision = job.working.Revision
	}
	pendingRaw, err := json.Marshal(state.Pending)
	if err != nil {
		return out, err
	}
	boundary := sha256.Sum256(pendingRaw)
	out.Checkpoint = seam.PolicyParkCheckpoint{SchemaVersion: seam.PolicyParkCheckpointSchema,
		OperationID: job.op.operationID, PendingAttemptID: attemptID, Phase: phase,
		WorkingRevision: revision, BoundaryDigest: hex.EncodeToString(boundary[:]), State: raw,
		BeforeProviderRequest: phase == "dispatch" && revision == 0 && !state.PossibleProviderEffect && state.LastActual == nil &&
			len(state.ResponseParts) == 0 && len(state.Stream.Accumulated) == 0 && state.Stream.NextSequence == 0}
	return out, nil
}
