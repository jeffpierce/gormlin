package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routePlanShutdownFacts struct {
	entered chan struct{}
	release chan struct{}
	err     error
}

func (f *routePlanShutdownFacts) Append(context.Context, string, string, any) error { return nil }

func (f *routePlanShutdownFacts) Read(ctx context.Context, _, _ string, _ int) ([]json.RawMessage, bool, error) {
	if f.entered != nil {
		close(f.entered)
	}
	if f.release != nil {
		<-ctx.Done()
		<-f.release
		return nil, false, ctx.Err()
	}
	return nil, false, f.err
}

func TestPlanRouteCancellationDistinguishesCloseFromFailure(t *testing.T) {
	for _, tc := range []struct {
		name           string
		close          func(*Lanes)
		wantCode       seam.Code
		wantCause      string
		wantWarn       bool
		wantInfoReason string
	}{
		{
			name: "declined close",
			close: func(lanes *Lanes) {
				lanes.BeginReversibleClose()
				lanes.ResumeAfterDeclinedClose()
			},
			wantCode: seam.CodeCancelled, wantInfoReason: "cause=reversible_close",
		},
		{
			name:     "confirmed shutdown",
			close:    func(lanes *Lanes) { lanes.Retire() },
			wantCode: seam.CodeCancelled, wantCause: seam.HostShutdownCauseType,
		},
		{
			name:     "real failure",
			wantCode: seam.CodeProtocolUnqualified, wantWarn: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// WaitOrdinary returns once the job is counted done; the lane
			// worker logs job.settled after that, so the sink is shared.
			var logs syncBuffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			lanes := NewLanes(log)
			defer func() { _ = lanes.Close(context.Background()) }()
			facts := &routePlanShutdownFacts{err: errors.New("facts read failed")}
			if tc.name != "real failure" {
				facts.entered, facts.release = make(chan struct{}), make(chan struct{})
			}
			channel := &fakePageChannel{}
			router := &Router{ch: channel, log: log}
			env := Envelope{
				Kind: KindQuery, SchemaVersion: SchemaPlanState, CorrelationID: "plan-close",
				Payload: json.RawMessage(`{"conversation_id":"conversation"}`),
			}
			router.routePlan(env, Deps{Plan: plan.New(facts, log), Config: &startupConfigStub{}, Lanes: lanes}, log)
			if facts.entered != nil {
				select {
				case <-facts.entered:
				case <-time.After(time.Second):
					t.Fatal("plan facts read did not start")
				}
				tc.close(lanes)
				close(facts.release)
			}
			if err := lanes.WaitOrdinary(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := lanes.Close(context.Background()); err != nil {
				t.Fatal(err)
			}

			posts := channel.snapshot()
			if len(posts) != 1 {
				t.Fatalf("posts = %d, want 1", len(posts))
			}
			reply, ok := posts[0].payload.(errorPayload)
			if !ok {
				t.Fatalf("payload = %T, want errorPayload", posts[0].payload)
			}
			if reply.Error.Code != tc.wantCode || reply.Payload.CauseDetail != tc.wantCause {
				t.Fatalf("reply code=%q cause_detail=%q, want code=%q cause_detail=%q",
					reply.Error.Code, reply.Payload.CauseDetail, tc.wantCode, tc.wantCause)
			}
			logText := logs.String()
			if strings.Contains(logText, "level=WARN") != tc.wantWarn {
				t.Fatalf("WARN presence = %v, want %v; log: %s", strings.Contains(logText, "level=WARN"), tc.wantWarn, logText)
			}
			if tc.wantInfoReason != "" && !strings.Contains(logText, tc.wantInfoReason) {
				t.Fatalf("log %q does not contain %q", logText, tc.wantInfoReason)
			}
		})
	}
}
