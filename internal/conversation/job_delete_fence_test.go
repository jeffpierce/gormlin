package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainedJobResultFixture(t *testing.T) (*homes.Homes, *Store, seam.JobResultOutboxRecord) {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coord, err := createRootWithTitleSource(ctx, "fence-agent", "Result", "manual")
	if err != nil {
		t.Fatal(err)
	}
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
	result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, SourceReceiptID: "receipt", WaiterID: "waiter", Parent: seam.JobParent{Conversation: coord}, Outcome: seam.JobSucceeded}
	digest := sha256.Sum256([]byte("job\x00attempt\x00receipt\x00waiter\x00"))
	record := seam.JobResultOutboxRecord{ResultID: seam.OpaqueID(fmt.Sprintf("job-result-%x", digest)), Result: result}
	input, err := jobResultInput(result)
	if err != nil {
		t.Fatal(err)
	}
	command := seam.WakeCreateCommand{CommandID: record.ResultID, InboxOrigin: "job", InboxSourceRef: jobs.JobResultSourceRef(result.Source.JobID), Source: coord, Destination: coord, Input: input}
	publication := seam.JobResultPublication{ResultID: record.ResultID, Wake: seam.WakeAdmission{WorkOriginID: "wake", Source: coord, Destination: coord}}
	if err = s.appendJobWakeFact(ctx, coord.ConversationID, jobWakeFact{Phase: "prepared", ResultID: record.ResultID, ItemID: "wake", Command: &command, Publication: &publication}); err != nil {
		t.Fatal(err)
	}
	if err = s.appendJobWakeFact(ctx, coord.ConversationID, jobWakeFact{Phase: "published", ResultID: record.ResultID, ItemID: "wake", Publication: &publication}); err != nil {
		t.Fatal(err)
	}
	files := s.transcriptFiles
	op, commandID, message := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	content, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	response := seam.TextContent("done")
	assistantContent, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	resultJSON, err := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op, Causal: seam.Causal{CommandID: commandID}}, ConversationID: coord.ConversationID, MessageID: message, StandingAgentID: coord.StandingAgentID, Outcome: seam.OutcomeCompleted, ReceiptID: "receipt", Response: &response})
	if err != nil {
		t.Fatal(err)
	}
	item := seam.InboxItem{ItemID: "wake", ConversationID: coord.ConversationID, Origin: "job", SourceRef: command.InboxSourceRef, Content: input}
	req := CommitRequest{ConversationID: string(coord.ConversationID), OperationID: string(op), CommandID: string(commandID), UserMessage: Message{MessageID: string(message), Content: content, InboxItems: []seam.InboxItem{item}}, AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: assistantContent}, Result: resultJSON, ReceiptID: "receipt", TranscriptFiles: files}
	if _, err = commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err = s.VerifyJobResultPreserved(ctx, record); err != nil {
		t.Fatalf("fixture result not preserved: %v", err)
	}
	waiter := seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: result.Source, WaiterID: result.WaiterID}}, JobForegroundIntent: seam.JobForegroundIntent{Parent: result.Parent}, State: seam.JobWaiterTerminal, TransferCommandID: "detach", TransferReceiptID: "transfer"}
	body, err := json.Marshal(struct {
		Record   seam.JobRecord             `json:"record"`
		Waiter   seam.JobWaiter             `json:"waiter"`
		Delivery seam.JobResultOutboxRecord `json:"result_delivery"`
	}{Record: seam.JobRecord{JobTarget: result.Source, ReceiptID: result.SourceReceiptID, State: seam.JobTerminal, Outcome: result.Outcome}, Waiter: waiter, Delivery: record})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateDone, Body: body}); err != nil {
		t.Fatal(err)
	}
	return h, s, record
}

func jobResultFenceService(t *testing.T, h *homes.Homes, s *Store, record seam.JobResultOutboxRecord, acquired chan<- struct{}, proceed <-chan struct{}) *joblifecycle.Service {
	t.Helper()
	svc := joblifecycle.New(h.Jobs, nil)
	if err := svc.Register("command", joblifecycle.Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterDeleteGuard("command", func(ctx context.Context, job jobfiles.Job) error {
		return goals.VerifyCommandJobDisposition(ctx, h.Jobs, job)
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetDeleteFence("command", func(ctx context.Context, job jobfiles.Job) (func(), error) {
		result, err := jobs.DeleteResultToPreserve(job)
		if err != nil || result == nil {
			return nil, err
		}
		release, err := s.ProtectJobResultForDeletion(ctx, h.Jobs, *result)
		if err != nil {
			return nil, err
		}
		if acquired != nil {
			acquired <- struct{}{}
		}
		if proceed != nil {
			<-proceed
		}
		return release, nil
	}); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestJobResultFenceSerializesConversationDeletion(t *testing.T) {
	h, s, record := retainedJobResultFixture(t)
	acquired, proceed := make(chan struct{}, 1), make(chan struct{})
	svc := jobResultFenceService(t, h, s, record, acquired, proceed)
	jobDone, conversationDone := make(chan error, 1), make(chan error, 1)
	go func() { jobDone <- svc.Delete("job", "operator") }()
	select {
	case <-acquired:
	case err := <-jobDone:
		t.Fatalf("job delete failed before protection: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("job deletion did not acquire result protection")
	}
	go func() {
		_, err := s.DeleteConversation(context.Background(), seam.ConversationArchiveCommand{ConversationID: record.Result.Parent.Conversation.ConversationID, By: "operator"})
		conversationDone <- err
	}()
	select {
	case err := <-conversationDone:
		t.Fatalf("conversation deletion crossed the result lease: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(proceed)
	if err := <-jobDone; err != nil {
		t.Fatal(err)
	}
	if err := <-conversationDone; err != nil {
		t.Fatalf("conversation delete after lease: %v", err)
	}
}

func TestJobResultFenceMissingAndCancelled(t *testing.T) {
	t.Run("conversation deleted first", func(t *testing.T) {
		h, s, record := retainedJobResultFixture(t)
		if _, err := s.DeleteConversation(context.Background(), seam.ConversationArchiveCommand{ConversationID: record.Result.Parent.Conversation.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
		if err := jobResultFenceService(t, h, s, record, nil, nil).Delete("job", "operator"); err == nil {
			t.Fatal("deleted job without its original result")
		}
		if _, _, err := h.Jobs.ReadRetained("job"); err != nil {
			t.Fatalf("job not retained: %v", err)
		}
	})
	t.Run("cancel while lifecycle held", func(t *testing.T) {
		h, s, record := retainedJobResultFixture(t)
		lease, err := h.ConversationLifecycle().Acquire(context.Background(), string(record.Result.Parent.Conversation.ConversationID))
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		svc := jobResultFenceService(t, h, s, record, nil, nil)
		entered := make(chan struct{}, 1)
		if err = svc.SetDeleteFence("command", func(ctx context.Context, _ jobfiles.Job) (func(), error) {
			entered <- struct{}{}
			return s.ProtectJobResultForDeletion(ctx, h.Jobs, record)
		}); err != nil {
			t.Fatal(err)
		}
		go func() { done <- svc.DeleteContext(ctx, "job", "operator") }()
		<-entered
		select {
		case err := <-done:
			t.Fatalf("deletion passed held lifecycle gate: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		cancel()
		if err = <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
		if _, _, err = h.Jobs.ReadRetained("job"); err != nil {
			t.Fatalf("cancel removed job: %v", err)
		}
	})
	t.Run("different homes refused", func(t *testing.T) {
		_, s, record := retainedJobResultFixture(t)
		other, err := homes.Open(t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if release, err := s.ProtectJobResultForDeletion(context.Background(), other.Jobs, record); err == nil {
			if release != nil {
				release()
			}
			t.Fatal("different homes accepted")
		}
	})
	t.Run("cancel after proof", func(t *testing.T) {
		h, s, record := retainedJobResultFixture(t)
		acquired, proceed := make(chan struct{}, 1), make(chan struct{})
		svc := jobResultFenceService(t, h, s, record, acquired, proceed)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- svc.DeleteContext(ctx, "job", "operator") }()
		select {
		case <-acquired:
		case err := <-done:
			t.Fatalf("proof failed: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("proof did not complete")
		}
		cancel()
		close(proceed)
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel after proof: %v", err)
		}
		if _, _, err := h.Jobs.ReadRetained("job"); err != nil {
			t.Fatalf("cancel removed the job: %v", err)
		}
		lease, err := h.ConversationLifecycle().Acquire(context.Background(), string(record.Result.Parent.Conversation.ConversationID))
		if err != nil {
			t.Fatal(err)
		}
		lease.Release()
	})
}

type fenceReentrantSyncer struct {
	homes        *homes.Homes
	conversation seam.OpaqueID
}

func (s fenceReentrantSyncer) JobDropped(string, bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(s.conversation))
	if err == nil {
		lease.Release()
	}
	return err
}

func (fenceReentrantSyncer) JobRestored(jobfiles.Job) error { return nil }

func TestJobResultFenceReleasedBeforeOwnerReentry(t *testing.T) {
	h, s, record := retainedJobResultFixture(t)
	svc := joblifecycle.New(h.Jobs, nil)
	if err := svc.Register("command", fenceReentrantSyncer{homes: h, conversation: record.Result.Parent.Conversation.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterDeleteGuard("command", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetDeleteFence("command", func(ctx context.Context, _ jobfiles.Job) (func(), error) {
		return s.ProtectJobResultForDeletion(ctx, h.Jobs, record)
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("job", "operator"); err != nil {
		t.Fatalf("owner reentry was blocked: %v", err)
	}
}
