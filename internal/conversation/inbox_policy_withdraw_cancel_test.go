package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A withdrawal write that fails for its own reason while the gather's context
// also ends keeps its cause: the failed withdrawal is logged with it at every
// log level, and the gather returns the cancellation joined with it.
func TestWithdrawalWriteErrorDuringCancellationKeepsItsCause(t *testing.T) {
	s, target, goal, _, failed, _ := withdrawalFailureFixture(t)
	var buf bytes.Buffer
	h := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelError)
	s.log = slog.New(h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refusing := transcriptFileWrite
	transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
		if bytes.Contains(body, []byte(`"phase":"superseded"`)) {
			cancel() // the context ends while the write fails for its own reason
		}
		return refusing(file, body)
	}
	t.Cleanup(func() { transcriptFileWrite = refusing })
	_, err := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: target}, 0)
	if failed.Load() != 1 || !errors.Is(err, context.Canceled) || err == nil || !strings.Contains(err.Error(), "withdrawal write refused") {
		t.Fatalf("gather err=%v failed_writes=%d; want the cancellation joined with the write's cause", err, failed.Load())
	}
	if got, ok := s.ReadInboxItem(goal.ItemID); !ok || got.State != "pending" {
		t.Fatalf("goal wake after the failed withdrawal: %+v", got)
	}
	log := buf.String()
	if !strings.Contains(log, `"msg":"conversation.wake.supersede_failed"`) || !strings.Contains(log, "withdrawal write refused") {
		t.Fatalf("at --log-level error the failed withdrawal's cause is not in the log:\n%s", log)
	}
}

// A tool-round gather whose context ends while a goal wake's withdrawal waits
// on the placement lease stops there: it returns the cancellation, prepares
// none of the other input under the dead context, and does not count the
// cancellation as a failed withdrawal.
func TestCancelledGoalWithdrawalStopsTheGather(t *testing.T) {
	s, target, items := claimFixture(t)
	var goal, other seam.InboxItem
	for _, item := range items {
		if item.Origin == "goal" {
			goal = item
		} else {
			other = item
		}
	}
	if goal.ItemID == "" || other.ItemID == "" {
		t.Fatalf("fixture items: %+v", items)
	}
	var buf bytes.Buffer
	s.log = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	lease, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(target.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.inboxSourcePolicy = func(context.Context, seam.InboxItem) (string, error) {
		// The withdrawal goes on to wait for the lease this test holds.
		go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		return "source_stopped", nil
	}
	batch, err := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: target}, 0)
	if !errors.Is(err, context.Canceled) || len(batch.Items) != 0 {
		t.Fatalf("gather cancelled during the withdrawal: items=%+v err=%v; want no batch and context.Canceled", batch.Items, err)
	}
	for _, item := range []seam.InboxItem{goal, other} {
		if got, ok := s.ReadInboxItem(item.ItemID); !ok || got.State != "pending" {
			t.Fatalf("item %s (%s) after the cancelled gather: %+v; want pending", item.ItemID, item.Origin, got)
		}
	}
	log := buf.String()
	if strings.Contains(log, "conversation.wake.supersede_failed") || !strings.Contains(log, "conversation.wake.supersede_stopped") {
		t.Fatalf("a cancellation must log supersede_stopped, not count as a failed withdrawal:\n%s", log)
	}
	if strings.Contains(log, "conversation.inbox.claim_write_failed") || strings.Contains(log, "conversation.inbox.claim_aborted") {
		t.Fatalf("the cancelled gather went on to claim the rest of the batch:\n%s", log)
	}
}
