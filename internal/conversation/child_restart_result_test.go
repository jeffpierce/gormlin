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

func TestColdChildProviderResultDiscoveryAndCapture(t *testing.T) {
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

	// Discard process invocation projection and reconstruct the actual restart
	// authority from the retained child assignment and transcript.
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
	candidates, err := reopened.RestartChildCandidates()
	if err != nil {
		t.Fatal(err)
	}
	var candidate ChildRestartCandidate
	for _, item := range candidates {
		if item.Origin == entry.Admission.WorkOriginID {
			candidate = item
			break
		}
	}
	if candidate.Origin == "" {
		t.Fatal("restart candidate unavailable")
	}
	selected, err := reopened.ClassifyRestartCandidate(ctx, candidate)
	if err != nil || selected.Case != RestartResult || selected.Source == nil {
		t.Fatalf("result discovery: %+v %v", selected, err)
	}
	producer, err := reopened.OpenRestartedMessageProducer(ctx, candidate)
	if err != nil {
		t.Fatal(err)
	}
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: entry.Admission.ProducerRevision, ChildWorkOriginID: candidate.Origin, Source: *selected.Source}
	obs, err := reopened.CaptureChildResult(ctx, producer, command)
	if err != nil || obs.OriginalOperationID != result.OperationID || obs.InvocationID == "" || obs.Outcome != result.Outcome || obs.Response == nil {
		t.Fatalf("cold result capture: %+v %v", obs, err)
	}
	again, err := reopened.CaptureChildResult(ctx, producer, command)
	if err != nil || again.ResultID != obs.ResultID || again.ReceiptID != obs.ReceiptID {
		t.Fatalf("cold capture replay: %+v %v", again, err)
	}
	selected, err = reopened.ClassifyRestartCandidate(ctx, candidate)
	if err != nil || selected.Case != RestartNoDelivery {
		t.Fatalf("captured result without a selection did not settle for review: %+v %v", selected, err)
	}
	changed := command
	changed.Source.OperationID = seam.NewOpaqueID()
	if _, err = reopened.CaptureChildResult(ctx, producer, changed); err == nil {
		t.Fatal("changed source operation accepted")
	}
	changed = command
	changed.CommandID, changed.Source.ReceiptID = seam.NewOpaqueID(), seam.NewOpaqueID()
	if _, err = reopened.CaptureChildResult(ctx, producer, changed); err == nil {
		t.Fatal("changed source receipt accepted")
	}
	other := entry.Admission.Producer
	other.PrincipalID = "different-principal"
	foreign, err := reopened.NewWorkProducer(ctx, other, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.CaptureChildResult(ctx, foreign, command); err == nil {
		t.Fatal("different producer accepted")
	}
}
