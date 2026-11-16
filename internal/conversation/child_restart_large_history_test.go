package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartHistoryBytes is a retained history the earlier fixed 700 ms
// classification budget could not read: classification of this fixture took
// about 1.3 s at 10 MiB and 2.4 s at 20 MiB.
const restartHistoryBytes = 12 << 20

// A restarted child whose retained history is large is classified within the
// deadline sized to that history, and the answer is the one the history holds.
func TestRestartClassificationLargeHistory(t *testing.T) {
	ctx := context.Background()
	s, candidate, _ := restartHistoryFixture(t, ctx, restartHistoryBytes)
	c, err := s.ClassifyRestartCandidate(ctx, candidate)
	if err != nil || c.Case != RestartResult || c.Source == nil {
		t.Fatalf("classification of a large history: case=%q err=%v inspection=%+v", c.Case, err, c.Inspection)
	}
	in := c.Inspection
	if in.TranscriptBytes < restartHistoryBytes || in.Deadline < RestartInspectionBudget(restartHistoryBytes, in.Transcripts) || in.Elapsed >= in.Deadline {
		t.Fatalf("inspection does not describe the read: %+v", in)
	}
	t.Logf("classified %d bytes in %d transcripts in %v of a %v deadline", in.TranscriptBytes, in.Transcripts, in.Elapsed, in.Deadline)
}

// Appends made while the restart classification reads (the parent
// conversation in active use) neither fail the read nor change its answer; the
// next classification reads them.
func TestRestartClassificationWhileAppended(t *testing.T) {
	ctx := context.Background()
	t.Run("appends after the pinned instant", func(t *testing.T) {
		s, candidate, manifest := restartHistoryFixture(t, ctx, 1<<20)
		files, err := s.archiveFiles()
		if err != nil {
			t.Fatal(err)
		}
		pinned, holder := withWorkReplayPin(ctx, files)
		if _, err = holder.get(); err != nil {
			t.Fatal(err)
		}
		// A retained decision for the same child would be classified first,
		// so it shows which instant the answer belongs to.
		appendRestartDecision(t, ctx, s, manifest)
		appendHistory(t, ctx, s, manifest.Parent.ConversationID, 64<<10)
		c, err := s.ClassifyRestartCandidate(pinned, candidate)
		if err != nil || c.Case != RestartResult {
			t.Fatalf("pinned classification: case=%q err=%v", c.Case, err)
		}
		c, err = s.ClassifyRestartCandidate(ctx, candidate)
		if err != nil || c.Case != RestartDecision {
			t.Fatalf("next classification did not read the appended decision: case=%q err=%v", c.Case, err)
		}
	})
	t.Run("appends during the read", func(t *testing.T) {
		s, candidate, manifest := restartHistoryFixture(t, ctx, restartHistoryBytes)
		files, err := s.archiveFiles()
		if err != nil {
			t.Fatal(err)
		}
		pinned, holder := withWorkReplayPin(ctx, files)
		stop, appended := make(chan struct{}), make(chan error, 1)
		started := make(chan struct{})
		go func() {
			var once sync.Once
			for generation := int64(1 << 30); ; generation++ {
				select {
				case <-stop:
					appended <- nil
					return
				default:
				}
				if err := appendParentTurn(ctx, s, manifest.Parent.ConversationID, generation); err != nil {
					appended <- err
					return
				}
				once.Do(func() { close(started) })
			}
		}()
		<-started
		c, err := s.ClassifyRestartCandidate(pinned, candidate)
		during, _ := transcriptEpochSnapshot(files)
		close(stop)
		if appendErr := <-appended; appendErr != nil {
			t.Fatal(appendErr)
		}
		if err != nil || c.Case != RestartResult {
			t.Fatalf("classification while appended: case=%q err=%v", c.Case, err)
		}
		pin := holder.current()
		if pin == nil || during == pin.token {
			t.Fatalf("no append landed while the classification read; the case was not exercised")
		}
		path, _, _ := s.transcriptFiles.path(string(manifest.Parent.ConversationID))
		if info, statErr := os.Stat(path); statErr != nil || info.Size() <= pin.byID[string(manifest.Parent.ConversationID)].info.Size() {
			t.Fatalf("parent transcript did not grow past its pinned length: %v", statErr)
		}
		t.Logf("classified in %v while %d transcript mutations landed", c.Inspection.Elapsed, during-pin.token)
	})
}

// restartHistoryFixture is one restarted child with a retained provider result
// and a parent transcript of at least size bytes, reopened as after a restart.
func restartHistoryFixture(t *testing.T, ctx context.Context, size int64) (*Store, ChildRestartCandidate, coldWorkManifest) {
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
	candidates, err := s.RestartChildCandidates()
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.Origin == entry.Admission.WorkOriginID && candidate.ResultID == "" {
			return s, candidate, manifest
		}
	}
	t.Fatal("restart candidate unavailable")
	return nil, ChildRestartCandidate{}, manifest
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

// appendRestartDecision retains a refused second dispatch of the first child.
func appendRestartDecision(t *testing.T, ctx context.Context, s *Store, manifest coldWorkManifest) seam.WorkAdmissionDecision {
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
