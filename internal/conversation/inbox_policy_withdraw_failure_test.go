package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal wake the source policy withdraws, whose withdrawal cannot be written,
// stays pending without stalling the other input: the tool-round batch is
// delivered after one failed write, and the next gather withdraws it again.
func TestFailedGoalWithdrawalDeliversTheRestAfterOneWrite(t *testing.T) {
	s, target, goal, other, failed, failing := withdrawalFailureFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	batch, err := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: target}, 0)
	if err != nil || len(batch.Items) != 1 || batch.Items[0].ItemID != other.ItemID {
		t.Fatalf("tool-round batch after a failed withdrawal: %+v err=%v failed_writes=%d", batch.Items, err, failed.Load())
	}
	if n := failed.Load(); n != 1 {
		t.Fatalf("failed withdrawal writes=%d; want 1", n)
	}
	if got, ok := s.ReadInboxItem(goal.ItemID); !ok || got.State != "pending" {
		t.Fatalf("goal wake after the failed withdrawal: %+v", got)
	}
	failing.Store(false)
	if _, err := s.PrepareInboxStart(context.Background(), target.ConversationID); err != nil {
		t.Fatalf("next gather: %v", err)
	}
	if got, ok := s.ReadInboxItem(goal.ItemID); !ok || got.State != "cancelled" {
		t.Fatalf("goal wake at the next gather: %+v", got)
	}
}

// At a next-turn boundary the same failure must not read as a changed batch:
// the message loop gathers again at once on inbox_batch_changed.
func TestFailedGoalWithdrawalKeepsTheNextTurnBatch(t *testing.T) {
	s, target, _, other, failed, _ := withdrawalFailureFixture(t)
	ctx := context.Background()
	pending, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(pending) != 1 || pending[0].ItemID != other.ItemID {
		t.Fatalf("next-turn gather: %+v %v", pending, err)
	}
	if err := s.claimInboxStart(ctx, claimCommand(target, pending), seam.NewOpaqueID()); err != nil {
		t.Fatalf("next-turn claim after a failed withdrawal: %v (failed_writes=%d)", err, failed.Load())
	}
}

// At --log-level error a withdrawal that keeps failing still leaves its cause:
// one retried INFO per failed write, one WARN per failing wait, and the
// recovered receipt when the withdrawal lands; never an ERROR.
func TestFailedGoalWithdrawalLogsAtEveryLevel(t *testing.T) {
	s, target, goal, _, failed, failing := withdrawalFailureFixture(t)
	var buf bytes.Buffer
	h := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelError)
	s.log = slog.New(h)
	count := func(level, msg string) int {
		return strings.Count(buf.String(), `"level":"`+level+`","msg":"`+msg+`"`)
	}
	ctx := context.Background()
	for range 5 {
		if _, err := s.PrepareInboxStart(ctx, target.ConversationID); err != nil {
			t.Fatalf("gather during the failing wait: %v", err)
		}
	}
	failing.Store(false)
	if _, err := s.PrepareInboxStart(ctx, target.ConversationID); err != nil {
		t.Fatalf("gather after the write works: %v", err)
	}
	if got, ok := s.ReadInboxItem(goal.ItemID); !ok || got.State != "cancelled" {
		t.Fatalf("goal wake after the write works: %+v", got)
	}
	if n := failed.Load(); n != 5 || count("INFO", "conversation.wake.supersede_failed") != 5 ||
		count("WARN", "conversation.wake.supersede_still_failing") != 1 || count("INFO", "conversation.wake.supersede_recovered") != 1 ||
		strings.Count(buf.String(), `"cause":"`) < 6 || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("failed writes=%d: want 5 retried INFO with causes, 1 WARN, 1 recovered, no ERROR:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), `"outcome":"withdrawn"`) || !strings.Contains(buf.String(), `"failed_withdrawals":5`) {
		t.Fatalf("recovered receipt: want outcome withdrawn after 5 failures:\n%s", buf.String())
	}
}

func withdrawalFailureFixture(t *testing.T) (*Store, seam.ConversationCoordinate, seam.InboxItem, seam.InboxItem, *atomic.Int64, *atomic.Bool) {
	t.Helper()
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
	s.inboxSourcePolicy = func(context.Context, seam.InboxItem) (string, error) { return "source_stopped", nil }
	failed := &atomic.Int64{}
	failing := &atomic.Bool{}
	failing.Store(true)
	previous := transcriptFileWrite
	transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
		if failing.Load() && bytes.Contains(body, []byte(`"phase":"superseded"`)) {
			failed.Add(1)
			return 0, errors.New("withdrawal write refused")
		}
		return previous(file, body)
	}
	t.Cleanup(func() { transcriptFileWrite = previous })
	return s, target, goal, other, failed, failing
}
