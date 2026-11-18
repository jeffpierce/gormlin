package message

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type nativeCompactionDecisionAdapter struct {
	seam.ProviderAdapter
	result  seam.NativeContextCompactionResult
	capture *seam.DispatchRequest
}

func (a nativeCompactionDecisionAdapter) CompactContext(_ context.Context, req seam.DispatchRequest) (seam.NativeContextCompactionResult, error) {
	if a.capture != nil {
		*a.capture = req
	}
	return a.result, nil
}

type nativeCompactionNoCheckpoint struct{ saves int }

func (s *nativeCompactionNoCheckpoint) BeginNativeContextCompaction(context.Context, seam.NativeContextCompactionIntent) error {
	return nil
}
func (s *nativeCompactionNoCheckpoint) ResolveNativeContextCompaction(context.Context, seam.ContextCheckpointTarget, string, *seam.UnderlyingCause) error {
	return nil
}
func (s *nativeCompactionNoCheckpoint) ConfirmNativeContextCompaction(context.Context, seam.ContextCheckpointTarget, seam.ContinuationDecision, seam.NativeContextCompactionObservation) (*seam.NativeContextCheckpoint, error) {
	s.saves++
	return nil, nil
}
func (s *nativeCompactionNoCheckpoint) LoadUnresolvedNativeContextCompaction(context.Context, seam.ContextCheckpointTarget, seam.OpaqueID) (*seam.NativeContextCompactionRecord, error) {
	return nil, nil
}

func (s *nativeCompactionNoCheckpoint) SaveNativeContextCheckpoint(context.Context, seam.ContextCheckpointTarget, seam.NativeContextCheckpoint) error {
	s.saves++
	return nil
}
func (s *nativeCompactionNoCheckpoint) LoadNativeContextCheckpoint(context.Context, seam.ContextCheckpointTarget, seam.OpaqueID) (*seam.NativeContextCheckpoint, error) {
	return nil, nil
}

func TestNativeCompactionRemoteImportDoesNotInventCheckpoint(t *testing.T) {
	home, err := seam.NewCodexAccountHomeAffinity("account-one")
	if err != nil {
		t.Fatal(err)
	}
	prior := seam.ContinuationDecision{NativeHome: home, Mode: seam.ContinuationResume, CredentialSource: "selected-account",
		SourceHead: "saved-head", SourceGeneration: 3, SourceReceipt: "source-receipt", NativeContextCheckpointID: "old-thread-checkpoint",
		Session: &seam.ProviderSession{ProviderSessionID: "old-thread", ProviderTurnID: "saved-turn"}}
	imported := prior
	imported.Mode, imported.Reason = seam.ContinuationImport, "remote_tip_mismatch_import"
	imported.Session, imported.NativeContextCheckpointID = nil, ""
	for _, mismatch := range []bool{false} {
		t.Run(map[bool]string{false: "same accepted source", true: "changed account"}[mismatch], func(t *testing.T) {
			decision := imported
			if mismatch {
				decision.NativeHome.AccountID = "another-account"
			}
			checkpoints := &nativeCompactionNoCheckpoint{}
			a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), nativeContextCheckpoints: checkpoints}
			job := &dispatchJob{op: &opState{forceContextSummary: true}}
			job.cmd.ConversationID = "retained-conversation"
			req := seam.DispatchRequest{Command: job.cmd, Continuation: &seam.ContinuationControl{Decision: prior}}
			req.History.Conversation.HeadID, req.History.Conversation.Generation = prior.SourceHead, prior.SourceGeneration
			var budgeted *seam.DispatchContextBudget
			out, err := a.prepareNativeContext(context.Background(), job, nativeCompactionDecisionAdapter{
				result: seam.NativeContextCompactionResult{Decision: decision}}, req, &budgeted)
			if checkpoints.saves != 0 {
				t.Fatal("an import was falsely retained as completed remote compaction")
			}
			if mismatch {
				if err == nil || !job.op.forceContextSummary {
					t.Fatal("changed accepted account was consumed as a successful context request")
				}
				return
			}
			if err != nil || job.op.forceContextSummary || out.Continuation.Decision.Mode != seam.ContinuationImport ||
				out.Continuation.Decision.Session != nil || out.Continuation.Decision.NativeContextCheckpointID != "" {
				t.Fatalf("deliberate import was not carried into normal dispatch: %+v, error %v", out.Continuation, err)
			}
			if req.Continuation.Decision.Mode != seam.ContinuationResume || req.History.Conversation.HeadID != prior.SourceHead {
				t.Fatal("native qualification rewrote the retained request source")
			}
		})
	}
}

func TestNativeCompactionReceivesAcceptedToolAndAgentSnapshot(t *testing.T) {
	home, _ := seam.NewCodexAccountHomeAffinity("account-one")
	prior := seam.ContinuationDecision{NativeHome: home, Mode: seam.ContinuationResume, CredentialSource: "selected-account",
		SourceHead: "saved-head", SourceGeneration: 3, SourceReceipt: "source-receipt",
		Session: &seam.ProviderSession{ProviderSessionID: "old-thread", ProviderTurnID: "saved-turn"}}
	imported := prior
	imported.Mode, imported.Reason, imported.Session = seam.ContinuationImport, "remote_tip_mismatch_import", nil
	definitions := []seam.ToolDefinition{{Name: "accepted_tool", Description: "frozen description", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	agent := &seam.StandingAgentDefinition{StandingAgentID: "agent-one", Instructions: "accepted instruction"}
	var captured seam.DispatchRequest
	registry := tools.NewRegistry()
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), nativeContextCheckpoints: &nativeCompactionNoCheckpoint{}, toolRegistry: registry}
	job := &dispatchJob{op: &opState{forceContextSummary: true}, hostDefinitions: definitions, agentDefinition: agent}
	job.cmd.ConversationID = "retained-conversation"
	req := seam.DispatchRequest{Command: job.cmd, Continuation: &seam.ContinuationControl{Decision: prior}, AgentDefinition: agent}
	req.History.Conversation.HeadID, req.History.Conversation.Generation = prior.SourceHead, prior.SourceGeneration
	childInput, err := json.Marshal(map[string]any{
		"schema_version": seam.ChildResultInputSchema,
		"observation": map[string]any{
			"result_id": "result-native", "child": map[string]any{"conversation_id": "child-native"}, "outcome": "completed",
			"response": seam.TextContent("native final report"), "accepted_input": "private child brief",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req.Command.Input = seam.TextContent(string(childInput))
	req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent(string(childInput))}}
	var budgeted *seam.DispatchContextBudget
	_, err = a.prepareNativeContext(context.Background(), job, nativeCompactionDecisionAdapter{capture: &captured,
		result: seam.NativeContextCompactionResult{Decision: imported}}, req, &budgeted)
	// The import starts a new thread from Gormlin's summary; this Authority has
	// no checkpoint store, so that step stops with its named cause.
	if err != nil && !strings.Contains(err.Error(), "cannot save the summary a new native thread starts from") {
		t.Fatal(err)
	}
	if captured.HostTools == nil || !reflect.DeepEqual(captured.HostTools.Definitions, definitions) {
		t.Fatalf("compactor did not receive accepted tool definitions: %#v", captured.HostTools)
	}
	if captured.AgentDefinition != agent {
		t.Fatal("compactor request lost the accepted standing-agent definition")
	}
	for name, content := range map[string]seam.Content{"current": captured.Command.Input, "history": captured.History.Entries[0].Input} {
		if len(content.Blocks) != 1 || !strings.Contains(content.Blocks[0].Text, "native final report") || strings.Contains(content.Blocks[0].Text, "private child brief") {
			t.Fatalf("compactor %s view was not safely projected: %#v", name, content)
		}
	}
	if req.Command.Input.Blocks[0].Text != string(childInput) || req.History.Entries[0].Input.Blocks[0].Text != string(childInput) {
		t.Fatal("native compaction projection mutated the accepted request or saved history")
	}
}
