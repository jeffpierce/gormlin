package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A later process captures a child's retained provider result from its
// transcript, exactly once, and only for the exact source and producer.
func TestColdChildProviderResultCapture(t *testing.T) {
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
	manifest := writeColdWorkFixture(t, ctx, s)
	entry := manifest.Entries[0]
	response := seam.TextContent("retained synthetic answer")
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: entry.Accepted.OperationID, Causal: seam.Causal{CommandID: entry.Command.CommandID}, CreatedAt: time.Now().UTC()},
		ConversationID: entry.Accepted.ConversationID, StandingAgentID: entry.Accepted.StandingAgentID, MessageID: entry.Accepted.MessageID,
		MessageGeneration: entry.Accepted.MessageGeneration, ReceiptID: entry.Accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(entry.Command.Target.Generation), raw, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Discard the process's invocation projection and child state, as a
	// restart does; the later process reads the retained assignment and transcript.
	work.mu.Lock()
	delete(work.invocations, entry.Admission.WorkOriginID)
	work.mu.Unlock()
	pendingRoot, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	childStates.mu.Lock()
	delete(childStates.byStore, s)
	delete(childStates.byRoot, pendingRoot)
	childStates.mu.Unlock()
	reopened := NewStore(h, nil)
	if err = reopened.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err = reopened.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	producer := childOwnProducer(t, ctx, reopened, entry.Admission)
	source := seam.ChildResultSource{Kind: childSourceProvider, OperationID: entry.Accepted.OperationID, ReceiptID: entry.Accepted.ReceiptID}
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: entry.Admission.ProducerRevision, ChildWorkOriginID: entry.Admission.WorkOriginID, Source: source}
	obs, err := reopened.CaptureChildResult(ctx, producer, command)
	if err != nil || obs.OriginalOperationID != result.OperationID || obs.InvocationID == "" || obs.Outcome != result.Outcome || obs.Response == nil {
		t.Fatalf("cold result capture: %+v %v", obs, err)
	}
	again, err := reopened.CaptureChildResult(ctx, producer, command)
	if err != nil || again.ResultID != obs.ResultID || again.ReceiptID != obs.ReceiptID {
		t.Fatalf("cold capture replay: %+v %v", again, err)
	}
	// A retry from the same source receipt is answered with the saved result,
	// whichever producer or operation id carries it.
	changed := command
	changed.Source.OperationID = seam.NewOpaqueID()
	if same, err := reopened.CaptureChildResult(ctx, producer, changed); err != nil || same.ResultID != obs.ResultID {
		t.Fatalf("a changed source operation was not answered with the saved result: %+v %v", same, err)
	}
	other := entry.Admission.Producer
	other.PrincipalID = "different-principal"
	foreign, err := reopened.NewWorkProducer(ctx, other, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if same, err := reopened.CaptureChildResult(ctx, foreign, command); err != nil || same.ResultID != obs.ResultID {
		t.Fatalf("another producer was not answered with the saved result: %+v %v", same, err)
	}
}
