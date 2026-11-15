package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLegacyJobResultRecoversOnlyExactHostToolEvidence(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	revision := seam.ConfigRevisionInt(1)
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conversation"}}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "operation", ConfigRevision: revision}, State: seam.AcceptanceAccepted,
		CommandID: "command", ReceiptID: "receipt", ConversationID: "conversation", StandingAgentID: "agent", ConversationHeadID: "head", ExpectedConversationGeneration: 1, SelectedBinding: binding}
	producer := seam.JobProducer{PrincipalID: "principal", OperationID: "operation", UsageAttemptID: "usage", ToolCallID: "tool", ConversationID: "conversation", StandingAgentID: "agent", ConfigRevision: revision, Origin: &origin}
	parent := seam.JobParent{OperationID: "operation", CommandID: "command", ReceiptID: "receipt", UsageAttemptID: "usage", ConfigRevision: revision,
		Conversation: seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head", Generation: 1},
		Binding:      seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", BillingLaneID: "payer"}}
	target := seam.JobTarget{JobID: "job", JobAttemptID: "job-attempt"}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "tool", Content: seam.TextContent(`{"job_id":"job","job_attempt_id":"job-attempt"}`)}}
	turns := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 1, Role: seam.WorkingTurnAssistant, SourceUsageAttemptID: "usage", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "tool", Name: "exec"}}}}},
		{Sequence: 2, Role: seam.WorkingTurnUser, SourceUsageAttemptID: "usage", Content: seam.Content{Blocks: []seam.ContentBlock{result}}},
	}}
	raw, _ := json.Marshal(accepted)
	if _, err = s.transcriptFiles.AppendAdmission(ctx, "conversation", "operation", 1, raw, origin); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.transcriptFiles.AppendMessage(ctx, Message{MessageID: "assistant", ConversationID: "conversation", Content: json.RawMessage(`{"blocks":[]}`), WorkingTurns: turns}, 2, "assistant", "operation"); err != nil {
		t.Fatal(err)
	}
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = legacyPolicyUsageFixture{"usage": {Attribution: seam.UsageAttribution{AttemptID: "usage", OperationID: "operation", ConversationID: "conversation", StandingAgentID: "agent", SelectedBinding: binding, CredentialReferenceID: "credential", CredentialGeneration: 1, Metadata: seam.UsageBindingMetadata{BillingLaneID: "payer"}}}}
	usageSource.mu.Unlock()
	t.Cleanup(func() { usageSource.mu.Lock(); usageSource.source = previous; usageSource.mu.Unlock() })
	_, got, err := s.recoverJobProducer(ctx, producer, parent, false, target)
	if err != nil || got.UsageAttemptID != "usage" {
		t.Fatalf("exact retained witness refused: %+v %v", got, err)
	}
	other := target
	other.JobAttemptID = "other"
	if _, _, err = s.recoverJobProducer(ctx, producer, parent, false, other); err == nil {
		t.Fatal("different job attempt accepted")
	}
	usageSource.mu.Lock()
	usageSource.source = legacyPolicyUsageFixture{"usage": {Attribution: seam.UsageAttribution{AttemptID: "usage", OperationID: "operation", ConversationID: "conversation", StandingAgentID: "agent", SelectedBinding: binding, CredentialReferenceID: "other", CredentialGeneration: 1, Metadata: seam.UsageBindingMetadata{BillingLaneID: "payer"}}}}
	usageSource.mu.Unlock()
	if _, _, err = s.recoverJobProducer(ctx, producer, parent, false, target); err == nil {
		t.Fatal("different producing credential accepted")
	}
	state := &transcriptFileState{ordered: []transcriptFileLine{{Kind: "message", Role: "assistant", OperationID: "operation", Message: &TranscriptFileMessage{WorkingTurns: turns}}}}
	turns.Turns[1].ControlLinks = []seam.WorkingTurnControlLink{{InboxItemID: "untrusted"}}
	if retainedJobToolWitness(state, producer, target) {
		t.Fatal("inbox-supplied tool result accepted")
	}
	turns.Turns[1].ControlLinks = nil
	turns.Turns[1].SourceUsageAttemptID = "different"
	if retainedJobToolWitness(state, producer, target) {
		t.Fatal("different source attempt accepted")
	}
	turns.Turns[1].SourceUsageAttemptID = "usage"
	turns.Turns[0], turns.Turns[1] = turns.Turns[1], turns.Turns[0]
	turns.Turns[0].Sequence, turns.Turns[1].Sequence = 1, 2
	if retainedJobToolWitness(state, producer, target) {
		t.Fatal("result before tool call accepted")
	}
	turns.Turns[0], turns.Turns[1] = turns.Turns[1], turns.Turns[0]
	turns.Turns[0].Sequence, turns.Turns[1].Sequence = 1, 2
	turns.Turns[1].Content.Blocks[0].ToolResult.Content.Blocks[0].Data = json.RawMessage(`{"job_id":"other","job_attempt_id":"job-attempt"}`)
	if retainedJobToolWitness(state, producer, target) {
		t.Fatal("conflicting tool result text and data accepted")
	}
	turns.Turns[1].Content.Blocks[0].ToolResult.Content.Blocks[0].Data = nil
	turns.Turns = append(turns.Turns, turns.Turns[0])
	if retainedJobToolWitness(state, producer, target) {
		t.Fatal("ambiguous tool call accepted")
	}
}
