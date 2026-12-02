package message

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodePolicyCheckpoint(checkpoint seam.PolicyParkCheckpoint) (policyCheckpointState, error) {
	var state policyCheckpointState
	if checkpoint.SchemaVersion != seam.PolicyParkCheckpointSchema || checkpoint.OperationID == "" ||
		checkpoint.PendingAttemptID == "" || checkpoint.Phase == "" || len(checkpoint.State) == 0 {
		return state, errors.New("message: policy checkpoint identity is incomplete")
	}
	decoder := json.NewDecoder(bytes.NewReader(checkpoint.State))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return policyCheckpointState{}, fmt.Errorf("message: policy checkpoint state is invalid: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return policyCheckpointState{}, errors.New("message: policy checkpoint state has trailing data")
	}
	pendingJSON, err := json.Marshal(state.Pending)
	if err != nil {
		return policyCheckpointState{}, fmt.Errorf("message: policy checkpoint pending request is invalid: %w", err)
	}
	boundary := sha256.Sum256(pendingJSON)
	if !matchesPolicyDigest(checkpoint.BoundaryDigest, boundary) {
		return policyCheckpointState{}, errors.New("message: policy checkpoint boundary digest does not match its pending request")
	}
	if state.Stream.StreamID == "" || state.Stream.NextSequence < 0 || len(state.UsageAttemptIDs) == 0 ||
		state.UsageAttemptIDs[len(state.UsageAttemptIDs)-1] != checkpoint.PendingAttemptID {
		return policyCheckpointState{}, errors.New("message: policy checkpoint stream or pending attempt identity is invalid")
	}
	seen := make(map[seam.OpaqueID]struct{}, len(state.UsageAttemptIDs))
	for _, id := range state.UsageAttemptIDs {
		if id == "" {
			return policyCheckpointState{}, errors.New("message: policy checkpoint usage attempt identity is empty")
		}
		if _, duplicate := seen[id]; duplicate {
			return policyCheckpointState{}, errors.New("message: policy checkpoint repeats a usage attempt")
		}
		seen[id] = struct{}{}
	}
	switch checkpoint.Phase {
	case "dispatch":
		if state.Pending.Purpose != "" || state.Summary != nil {
			return policyCheckpointState{}, errors.New("message: policy checkpoint dispatch phase contains summary state")
		}
	case "context_compaction":
		if state.Pending.Purpose != "context_compaction" || state.Summary == nil || state.Outer == nil {
			return policyCheckpointState{}, errors.New("message: policy checkpoint summary phase is incomplete")
		}
		if err := validatePolicySummaryCursor(*state.Summary, state.Canonical); err != nil {
			return policyCheckpointState{}, err
		}
	default:
		return policyCheckpointState{}, errors.New("message: policy checkpoint phase is unknown")
	}
	if err := validatePolicyNativeState(state); err != nil {
		return policyCheckpointState{}, err
	}
	return state, nil
}

// validatePolicySummaryCursor checks a retained summary cursor against the
// canonical pending request it parked: its frozen fields, the reserve its park
// kind guarantees, then its digest under its own PendingDigestVersion.
func validatePolicySummaryCursor(summary policySummaryCursor, canonical policyRequestState) error {
	maxInt := int(^uint(0) >> 1)
	if !validPolicyDigest(summary.SourceDigest) || summary.CoveredGeneration < 0 || summary.SourceOffset < 0 ||
		summary.PendingSourceBytes <= 0 || summary.SourceOffset > maxInt-summary.PendingSourceBytes || summary.ChunkIndex < 0 ||
		summary.WindowTokens <= 0 || summary.OutputTokens <= 0 || summary.OutputTokens >= summary.WindowTokens ||
		(summary.PendingOutputTokens > 0 && summary.PendingOutputTokens >= summary.WindowTokens) ||
		summary.EstimatedTokensBefore < 0 {
		return errors.New("message: policy checkpoint summary cursor is invalid")
	}
	if err := validatePolicySummaryReserve(summary, canonical); err != nil {
		return err
	}
	return validatePolicySummaryDigest(summary, canonical)
}

// validatePolicySummaryReserve accepts exactly the reserve relation of the park
// kind the cursor names. Every producer retains through retainPolicySummaryCursor
// (policy_checkpoint_capture.go:49): P = request.MaxTokens, RetryPending =
// request.ContextSummaryRetry, the compact marker iff the compact instruction.
// O = OutputTokens (the chunk loop's initial reserve, the same for every chunk
// and on resume), P = pendingOutputTokens() (absent on old cursors = O), W =
// ProviderWindowTokens (budget.ProviderWindow), larger =
// largerContextSummaryOutputReserve.
//
//	kind                          prompt   RetryPending  reserve                    producer: reserve / retry flag / retain
//	full first attempt            full     false         P == O                     context_summary_run.go:23/-/47; policy_summary_resume.go:110/-/134
//	full retry after a cap        full     true          P == larger(W, O)          context_summary_retry.go:105/113/122
//	compact first attempt         compact  false         P == max(1, O/2)           context_summary_compact.go:96/100/111, afterCap=false (context_summary_run.go:157)
//	  (full prompt cannot frame)
//	compact after a full cap      compact  true          P == max(1, O/2)           context_summary_compact.go:96/100/111, afterCap=true (context_summary_compact.go:78)
//	compact larger-reserve retry  compact  true          P == larger(W, max(1,O/2)) context_summary_compact.go:163/168/180 (first.MaxTokens = the compact first attempt's P)
//
// ef0e2c986 had no compact fallback: it wrote only the two full kinds, under the
// same larger(). larger(x) > x, so the two compact retry kinds never coincide.
func validatePolicySummaryReserve(summary policySummaryCursor, canonical policyRequestState) error {
	compact, known := summary.pendingInstruction()
	if !known {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid: unknown pending instruction version %q", summary.PendingInstructionVersion)
	}
	initial, pending, window := summary.OutputTokens, summary.pendingOutputTokens(), summary.ProviderWindowTokens
	larger := func(from int64) []int64 {
		if next, err := largerContextSummaryOutputReserve(window, from); err == nil {
			return []int64{next}
		}
		return nil // no larger reserve fits W: no retry of this kind was sent
	}
	half := max(int64(1), initial/2)
	kind, want := "full first attempt", []int64{initial}
	switch {
	case !compact && summary.RetryPending:
		kind, want = "full retry", larger(initial)
	case compact && !summary.RetryPending:
		kind, want = "compact first attempt", []int64{half}
	case compact:
		kind, want = "compact retry", append([]int64{half}, larger(half)...)
	}
	if !slices.Contains(want, pending) {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid: %s reserve %d, want one of %v (initial reserve %d, provider window %d)",
			kind, pending, want, initial, window)
	}
	// The kind table allows more than one reserve for some kinds, but capture
	// recorded the one the request sent (request.MaxTokens): that is the effective
	// reserve, and the resume sends this cursor's pending reserve.
	if pending != canonical.MaxTokens {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid: %s reserve %d does not match the canonical request max_tokens %d (digest version %q)",
			kind, pending, canonical.MaxTokens, summary.PendingDigestVersion)
	}
	return nil
}

// validatePolicySummaryDigest checks PendingRequestDigest under the cursor's own
// PendingDigestVersion, through PendingRequestDigest: "" is the legacy digest
// of the canonical request, byte for byte; PendingDigestV2 also binds the
// instruction text, which the allowlisted capture omits, so it is the one
// retainPolicySummaryCursor recorded: the compact instruction iff the compact
// marker, else the source view's full prompt. An unknown version is refused,
// never read as legacy.
func validatePolicySummaryDigest(summary policySummaryCursor, canonical policyRequestState) error {
	request, err := restorePolicyRequest(canonical, seam.DispatchRequest{})
	if err != nil {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid: canonical request: %w", err)
	}
	request.ContextPreparationInstructions = summaryFormatFor(summary.SourceView).instruction
	if compact, _ := summary.pendingInstruction(); compact {
		request.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	}
	if _, err = PendingRequestDigest(summary.PendingDigestVersion, request); err != nil {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid, not read as legacy: %w", err)
	}
	if !summary.pendingRequestMatches(request) {
		return fmt.Errorf("message: policy checkpoint summary cursor is invalid: pending request digest does not match the canonical request (digest version %q, instruction version %q)",
			summary.PendingDigestVersion, summary.PendingInstructionVersion)
	}
	return nil
}

func validatePolicyNativeState(state policyCheckpointState) error {
	if state.Pending.Continuation == nil {
		if !policyJSONEqual(state.Pending.InstructionRefs, seam.NativeStandingInstructionState{}) {
			return errors.New("message: policy checkpoint has native instructions without a continuation")
		}
		return nil
	}
	if state.Pending.Continuation.Mode == "" {
		return errors.New("message: policy checkpoint native continuation is inconsistent")
	}
	return nil
}

func restorePolicyRequest(state policyRequestState, runtime seam.DispatchRequest) (seam.DispatchRequest, error) {
	if (state.Continuation == nil) != (runtime.Continuation == nil) {
		return runtime, errors.New("message: reconstructed native continuation does not match the policy checkpoint")
	}
	if state.Continuation != nil && (runtime.Binding.ExecutionMode != seam.ExecutionModeNativeAgent ||
		!policyJSONEqual(runtime.Continuation.Decision, *state.Continuation) ||
		!policyJSONEqual(runtime.Continuation.StandingInstructions, state.InstructionRefs)) {
		return runtime, errors.New("message: reconstructed native continuation evidence does not match the policy checkpoint")
	}
	detached, err := clonePolicyRequestState(state)
	if err != nil {
		return runtime, fmt.Errorf("message: policy checkpoint request could not be detached: %w", err)
	}
	runtime.Command.Input = detached.Input
	runtime.Command.InboxBatch = detached.InboxBatch
	runtime.History = detached.History
	runtime.History.Recovery = detached.Recovery
	runtime.WorkingTurns = detached.WorkingTurns
	runtime.ContextSummary = detached.ContextSummary
	runtime.NativeThreadSeedPrepared = detached.NativeThreadSeedPrepared
	runtime.Keyframe = detached.Keyframe
	runtime.HostPromptAppends = append([]seam.HostPromptAppend(nil), detached.HostPromptAppends...)
	runtime.ContextCheckpointFact = detached.ContextCheckpointFact
	runtime.ContextPreparationNoEffect = detached.ContextPreparationNoEffect
	runtime.Purpose = detached.Purpose
	runtime.ContextSummaryRetry = detached.ContextSummaryRetry
	runtime.RequestSettings = detached.RequestSettings
	runtime.MaxTokens = detached.MaxTokens
	runtime.Temperature = detached.Temperature
	runtime.ReasoningEffort = detached.ReasoningEffort
	return runtime, nil
}

func restorePolicyStream(sink *sequencedSink, state policyStreamState, durableNext int64) error {
	if sink == nil || sink.streamID == "" || state.StreamID == "" || sink.streamID != state.StreamID ||
		durableNext < 0 || state.NextSequence < 0 || durableNext != state.NextSequence {
		return errors.New("message: policy checkpoint stream does not match the durable cursor")
	}
	accumulated, err := clonePolicyContentBlocks(state.Accumulated)
	if err != nil {
		return fmt.Errorf("message: policy checkpoint stream content could not be detached: %w", err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.expectedSeq = durableNext
	if durableNext == 0 {
		sink.last = nil
	} else {
		last := durableNext - 1
		sink.last = &last
	}
	sink.acc = accumulated
	return nil
}

func clonePolicyRequestState(state policyRequestState) (policyRequestState, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return policyRequestState{}, err
	}
	var out policyRequestState
	err = json.Unmarshal(raw, &out)
	return out, err
}

func clonePolicyContentBlocks(blocks []seam.ContentBlock) ([]seam.ContentBlock, error) {
	raw, err := json.Marshal(blocks)
	if err != nil {
		return nil, err
	}
	var out []seam.ContentBlock
	err = json.Unmarshal(raw, &out)
	return out, err
}

func policyJSONEqual(left, right any) bool {
	a, err := json.Marshal(left)
	if err != nil {
		return false
	}
	b, err := json.Marshal(right)
	return err == nil && bytes.Equal(a, b)
}

func matchesPolicyDigest(encoded string, expected [sha256.Size]byte) bool {
	actual, err := hex.DecodeString(encoded)
	return err == nil && len(actual) == sha256.Size && bytes.Equal(actual, expected[:])
}

func validPolicyDigest(encoded string) bool {
	actual, err := hex.DecodeString(encoded)
	return err == nil && len(actual) == sha256.Size
}
