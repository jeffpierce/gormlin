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

// A read that holds the diagnostic drainer is named in the log without any
// debug module: the 2026-11-13 stall left only the page's expiry receipts.
func TestALaneHoldIsReportedWithItsRequestAndWhatItWaitedOn(t *testing.T) {
	var out syncBuffer
	l := NewLanes(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer l.Close(context.Background())
	l.MarkReceived("slow-1", "gormlin.routing.pools.v1", false)
	l.MarkReceived("fast-1", "gormlin.global-work.query.v1", true)
	done := make(chan struct{}, 2)
	l.Submit(seam.LaneDiagnostic, "slow-1", func(ctx context.Context) {
		time.Sleep(laneHoldWarn + 50*time.Millisecond)
		depwait.Record(ctx, "ollama GET /api/tags", 1400*time.Millisecond)
		depwait.Record(ctx, "ollama GET /api/tags", 1300*time.Millisecond)
		done <- struct{}{}
	})
	l.Submit(seam.LaneDiagnostic, "fast-1", func(context.Context) { done <- struct{}{} })
	<-done
	<-done
	l.Close(context.Background())
	text := out.String()
	t.Log(strings.TrimSpace(text))
	for _, want := range []string{`msg="bridge: lane held"`, "lane=diagnostic", "schema=gormlin.routing.pools.v1",
		"correlation_id=slow-1", "queued_behind=1", `waited_on="ollama GET /api/tags x2 2700ms"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("hold receipt lacks %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, "correlation_id=fast-1") {
		t.Fatalf("a fast job was reported as a hold:\n%s", text)
	}
	if l.IsPoll("fast-1") || l.IsPoll("slow-1") {
		t.Fatal("marks outlived their jobs")
	}
}
