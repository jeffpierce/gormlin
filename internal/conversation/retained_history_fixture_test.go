package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedResultFixture is one child of an earlier process with a retained
// provider result and a parent transcript of at least size bytes, reopened as
// after a restart, with a producer of the child's own identity.
func retainedResultFixture(t *testing.T, ctx context.Context, size int64) (*Store, *WorkProducer, coldWorkManifest) {
	t.Helper()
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
	appendHistory(t, ctx, s, manifest.Parent.ConversationID, size)
	dropProcessChildState(t, s)
	s = NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err = s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	return s, childOwnProducer(t, ctx, s, entry.Admission), manifest
}

// childOwnProducer is a producer of the child's own admission identity, as the
// host opens one for a child of an earlier process.
func childOwnProducer(t *testing.T, ctx context.Context, s *Store, adm seam.ChildAdmission) *WorkProducer {
	t.Helper()
	producer, err := s.NewWorkProducer(ctx, adm.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return producer
}

// appendHistory grows a conversation with ordinary turns of a few KiB each
// until its transcript holds at least size bytes.
func appendHistory(t *testing.T, ctx context.Context, s *Store, conversation seam.OpaqueID, size int64) {
	t.Helper()
	path, _, err := s.transcriptFiles.path(string(conversation))
	if err != nil {
		t.Fatal(err)
	}
	for generation := int64(1000); ; generation += 128 {
		var batch []Message
		for g := generation; g < generation+128; g++ {
			batch = append(batch, historyTurn(conversation, g)...)
		}
		if _, err = s.transcriptFiles.AppendCopiedMessages(ctx, string(conversation), batch); err != nil {
			t.Fatal(err)
		}
		if info, statErr := os.Stat(path); statErr == nil && info.Size() >= size {
			return
		}
	}
}

func appendParentTurn(ctx context.Context, s *Store, conversation seam.OpaqueID, generation int64) error {
	_, err := s.transcriptFiles.AppendCopiedMessages(ctx, string(conversation), historyTurn(conversation, generation))
	return err
}

func historyTurn(conversation seam.OpaqueID, generation int64) []Message {
	body := strings.Repeat("An assistant paragraph with \"quotes\", code `x := y` and an escaped newline\\n. ", 50)
	content, _ := json.Marshal(seam.TextContent(body))
	var turn []Message
	for _, role := range []string{"user", "assistant"} {
		turn = append(turn, Message{MessageID: string(seam.NewOpaqueID()), ConversationID: string(conversation), Generation: generation, Role: role, Content: content, CreatedAt: time.Now().UTC()})
	}
	return turn
}

// appendRefusedRedispatch retains a refused second dispatch of the first child.
func appendRefusedRedispatch(t *testing.T, ctx context.Context, s *Store, manifest coldWorkManifest) seam.WorkAdmissionDecision {
	t.Helper()
	entry := manifest.Entries[0]
	cmd := entry.Command
	cmd.CommandID, cmd.Sequence = seam.NewOpaqueID(), 2
	accepted := entry.Accepted
	accepted.OperationID, accepted.CommandID, accepted.MessageID, accepted.ReceiptID = seam.NewOpaqueID(), cmd.CommandID, seam.NewOpaqueID(), seam.NewOpaqueID()
	accepted.State, accepted.Error = seam.AcceptanceRejected, &seam.TypedError{Code: seam.CodeConfigInvalid, Message: "synthetic refusal"}
	d := seam.WorkAdmissionDecision{SchemaVersion: seam.WorkAdmissionDecisionSchema, DecisionID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		WorkOriginID: entry.Admission.WorkOriginID, Command: cmd, Observation: accepted, Outcome: seam.OutcomeFailed, CreatedAt: time.Now().UTC()}
	if err := s.transcriptFiles.appendWorkDecision(ctx, string(cmd.Target.ConversationID), entry.Admission.Producer, d); err != nil {
		t.Fatal(err)
	}
	return d
}
