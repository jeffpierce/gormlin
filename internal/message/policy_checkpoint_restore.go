package message

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyCheckpointWire reads the parked summary cursor apart from the rest of
// the checkpoint, so a cursor that does not load cleanly is discarded instead
// of failing the whole park.
type policyCheckpointWire struct {
	policyCheckpointState
	Summary json.RawMessage `json:"summary,omitempty"`
}

func decodePolicyCheckpoint(checkpoint seam.PolicyParkCheckpoint) (policyCheckpointState, error) {
	var state policyCheckpointState
	if checkpoint.SchemaVersion != seam.PolicyParkCheckpointSchema || checkpoint.OperationID == "" ||
		checkpoint.PendingAttemptID == "" || checkpoint.Phase == "" || len(checkpoint.State) == 0 {
		return state, errors.New("message: policy checkpoint identity is incomplete")
	}
	decoder := json.NewDecoder(bytes.NewReader(checkpoint.State))
	decoder.DisallowUnknownFields()
	var wire policyCheckpointWire
	if err := decoder.Decode(&wire); err != nil {
		return policyCheckpointState{}, fmt.Errorf("message: policy checkpoint state is invalid: %w", err)
	}
	state = wire.policyCheckpointState
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return policyCheckpointState{}, errors.New("message: policy checkpoint state has trailing data")
	}
	pendingJSON, err := json.Marshal(state.Pending)
	if err != nil {
		return policyCheckpointState{}, fmt.Errorf("message: policy checkpoint pending request is invalid: %w", err)
	}
	boundary := sha256.Sum256(pendingJSON)
	var boundaryErr error
	if !matchesPolicyDigest(checkpoint.BoundaryDigest, boundary) {
		boundaryErr = errors.New("message: policy checkpoint boundary digest does not match its pending request")
		if checkpoint.Phase != "context_compaction" { // a dispatch park sends this pending request as is
			return policyCheckpointState{}, boundaryErr
		}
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
		if state.Pending.Purpose != "" || (len(wire.Summary) != 0 && string(wire.Summary) != "null") {
			return policyCheckpointState{}, errors.New("message: policy checkpoint dispatch phase contains summary state")
		}
	case "context_compaction":
		if state.Pending.Purpose != "context_compaction" || state.Outer == nil {
			return policyCheckpointState{}, errors.New("message: policy checkpoint summary phase is incomplete")
		}
		// Never a stuck park: a summary that does not load cleanly is thrown away
		// and the restored turn compacts again (Jeff's ruling, 2026-12-02). A
		// pending summary request that differs from its boundary digest is one.
		if boundaryErr != nil {
			state.summaryDiscarded = boundaryErr
		} else {
			state.Summary, state.summaryDiscarded = decodePolicySummaryCursor(wire.Summary, state.Canonical)
		}
	default:
		return policyCheckpointState{}, errors.New("message: policy checkpoint phase is unknown")
	}
	if err := validatePolicyNativeState(state); err != nil {
		return policyCheckpointState{}, err
	}
	return state, nil
}

// decodePolicySummaryCursor reads a parked summary cursor and its plain sanity
// checks: values in range, and the plain digest of the canonical request it
// parked, as ef0e2c986 checks it.
func decodePolicySummaryCursor(raw json.RawMessage, canonical policyRequestState) (*policySummaryCursor, error) {
	var summary policySummaryCursor
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&summary); err != nil {
		return nil, fmt.Errorf("message: parked summary cursor does not decode: %w", err)
	}
	maxInt := int(^uint(0) >> 1)
	if !validPolicyDigest(summary.SourceDigest) || summary.CoveredGeneration < 0 || summary.SourceOffset < 0 ||
		summary.PendingSourceBytes <= 0 || summary.SourceOffset > maxInt-summary.PendingSourceBytes || summary.ChunkIndex < 0 ||
		summary.WindowTokens <= 0 || summary.OutputTokens <= 0 || summary.OutputTokens >= summary.WindowTokens ||
		(summary.PendingOutputTokens > 0 && summary.PendingOutputTokens >= summary.WindowTokens) || summary.EstimatedTokensBefore < 0 {
		return nil, fmt.Errorf("message: parked summary cursor is invalid (source_offset %d, pending_source_bytes %d, chunk %d, window %d, output %d, pending_output %d)",
			summary.SourceOffset, summary.PendingSourceBytes, summary.ChunkIndex, summary.WindowTokens, summary.OutputTokens, summary.PendingOutputTokens)
	}
	canonicalJSON, err := json.Marshal(canonical)
	if err != nil {
		return nil, fmt.Errorf("message: parked summary canonical request is invalid: %w", err)
	}
	if !matchesPolicyDigest(summary.PendingRequestDigest, sha256.Sum256(canonicalJSON)) {
		return nil, errors.New("message: parked summary cursor's pending request digest does not match its canonical request")
	}
	return &summary, nil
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
