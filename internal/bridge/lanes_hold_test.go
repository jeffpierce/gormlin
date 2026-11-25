package bridge

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A keyed job that holds its key is named in the log without any debug module:
// the 2026-11-13 stall left only the page's expiry receipts. The receipt names
// the request, its key, how long it held it and what it waited on.
func TestAKeyedHoldIsReportedWithItsRequestKeyAndWhatItWaitedOn(t *testing.T) {
	var out syncBuffer
	l := NewLanes(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer l.Close(context.Background())
	l.MarkReceived("slow-1", "gormlin.routing.pools.v1", false)
	l.MarkReceived("fast-1", "gormlin.routing.pools.v1", true)
	done := make(chan struct{}, 2)
	started := make(chan struct{})
	key := ConversationKey("conv-hold")
	if ok, _ := l.dispatch(seam.LaneCommand, key, "slow-1", func(ctx context.Context) {
		close(started)
		time.Sleep(laneHoldReceipt + 100*time.Millisecond)
		depwait.Record(ctx, "ollama GET /api/tags", 400*time.Millisecond)
		depwait.Record(ctx, "ollama GET /api/tags", 300*time.Millisecond)
		done <- struct{}{}
	}, false, nil); !ok {
		t.Fatal("slow job refused")
	}
	<-started
	if ok, _ := l.dispatch(seam.LaneCommand, key, "fast-1", func(context.Context) { done <- struct{}{} }, false, nil); !ok {
		t.Fatal("fast job refused")
	}
	<-done
	<-done
	l.Close(context.Background())
	text := out.String()
	for _, want := range []string{`msg="bridge: lane held"`, "lane=command", "schema=gormlin.routing.pools.v1", "key=conversation:conv-hold",
		"correlation_id=slow-1", "queued_behind=1", "held_ms=", "queue_ms=", `waited_on="ollama GET /api/tags x2 700ms"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("hold receipt lacks %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, "lane held\" module=bridge receipt=true lane=command schema=gormlin.routing.pools.v1 key=conversation:conv-hold correlation_id=fast-1") {
		t.Fatalf("a fast job was reported as a hold:\n%s", text)
	}
	if l.IsPoll("fast-1") || l.IsPoll("slow-1") {
		t.Fatal("marks outlived their jobs")
	}
}

// An immediate job (a control press) is covered by the same receipt: schema,
// key "immediate", held_ms, and the log says nobody waited for it.
func TestAnImmediateJobIsReportedAsHeldToo(t *testing.T) {
	var out syncBuffer
	l := NewLanes(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer l.Close(context.Background())
	l.MarkReceived("stop-1", SchemaConversationStop, false)
	done := make(chan struct{})
	if ok, _ := l.SubmitRecovery(seam.LaneCancel, "stop-1", func(context.Context) {
		time.Sleep(laneHoldReceipt + 100*time.Millisecond)
		close(done)
	}); !ok {
		t.Fatal("refused")
	}
	<-done
	l.Close(context.Background())
	text := out.String()
	for _, want := range []string{`msg="bridge: lane held"`, "lane=cancel", "schema=" + SchemaConversationStop, "key=immediate", "held_ms=", "queued_behind=0", "no other request waited"} {
		if !strings.Contains(text, want) {
			t.Fatalf("immediate hold receipt lacks %s:\n%s", want, text)
		}
	}
}

// Every job, keyed or immediate, reports how long it queued when it starts.
func TestEveryJobReportsQueueMsWhenItStarts(t *testing.T) {
	var out syncBuffer
	l := NewLanes(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	done := make(chan struct{}, 2)
	l.SubmitRecovery(seam.LaneDiagnostic, "imm", func(context.Context) { done <- struct{}{} })
	l.dispatch(seam.LaneCommand, GoalKey("g1"), "keyed", func(context.Context) { done <- struct{}{} }, false, nil)
	<-done
	<-done
	l.Close(context.Background())
	text := out.String()
	for _, corr := range []string{"imm", "keyed"} {
		found := false
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "job.started") && strings.Contains(line, "correlation_id="+corr+" ") && strings.Contains(line, "queue_ms=") {
				found = true
			}
		}
		if !found {
			t.Fatalf("no job.started with queue_ms for %s:\n%s", corr, text)
		}
	}
}
