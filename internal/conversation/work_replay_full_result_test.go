package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dropProcessChildState ends this process's child assignment state for the
// store's data root, as a restart does. Child state is owned per data root, so
// a new Store on the same root otherwise keeps the earlier load and its
// boot-loaded origin set.
func dropProcessChildState(t *testing.T, s *Store) {
	t.Helper()
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	childStates.mu.Lock()
	state := childStates.byRoot[root]
	delete(childStates.byRoot, root)
	for store, candidate := range childStates.byStore {
		if store == s || candidate == state {
			delete(childStates.byStore, store)
		}
	}
	childStates.mu.Unlock()
}

func TestRetainedWorkFullResultExactAndArchived(t *testing.T) {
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
	// Restart candidates are minted only for assignments loaded at boot.
	dropProcessChildState(t, s)
	s = NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err = s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	candidates, err := s.RestartChildCandidates()
	if err != nil {
		t.Fatal(err)
	}
	var producer *WorkProducer
	for _, candidate := range candidates {
		if candidate.Origin == entry.Admission.WorkOriginID {
			producer, err = s.OpenRestartedMessageProducer(ctx, candidate)
			break
		}
	}
	if err != nil || producer == nil {
		t.Fatalf("producer: %v", err)
	}
	response := seam.TextContent("exact retained response")
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: entry.Accepted.OperationID, Causal: seam.Causal{CommandID: entry.Command.CommandID}},
		ConversationID: entry.Accepted.ConversationID, StandingAgentID: entry.Accepted.StandingAgentID, MessageID: entry.Accepted.MessageID,
		MessageGeneration: entry.Accepted.MessageGeneration, ReceiptID: entry.Accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response,
		FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportUnavailable}}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	keyframe := "original keyframe"
	if _, err = s.transcriptFiles.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(entry.Command.Target.Generation), raw, &keyframe, nil); err != nil {
		t.Fatal(err)
	}
	result.SentKeyframe = &keyframe
	for _, archived := range []bool{false, true} {
		if archived {
			if err = s.transcriptFiles.moveToArchive(string(result.ConversationID)); err != nil {
				t.Fatal(err)
			}
		}
		got, _, readErr := s.readRetainedWorkFullResult(ctx, producer, entry.Command, result.OperationID, result.ReceiptID)
		if readErr != nil || !reflect.DeepEqual(got, result) {
			t.Fatalf("archived=%v got=%+v err=%v", archived, got, readErr)
		}
		changed := entry.Command
		changed.Stream = !changed.Stream
		if _, _, err = s.readRetainedWorkFullResult(ctx, producer, changed, result.OperationID, result.ReceiptID); err == nil {
			t.Fatal("changed command accepted")
		}
		if _, _, err = s.readRetainedWorkFullResult(ctx, producer, entry.Command, result.OperationID, "wrong-receipt"); err == nil {
			t.Fatal("wrong receipt accepted")
		}
	}
	name, err := s.transcriptFiles.archivePath(string(result.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"kind":"result"`)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.readRetainedWorkFullResult(ctx, producer, entry.Command, result.OperationID, result.ReceiptID); err == nil {
		t.Fatal("torn result history accepted")
	}
}
