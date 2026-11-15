package imageimport

import (
	"context"
	"testing"
	"time"
)

// Pure session state: no store, uploader, transport or filesystem is installed.
func TestRepairExpiryPublishesTerminalExactlyOnce(t *testing.T) {
	for _, mode := range []string{"maintenance", "deadline", "cancel", "abort", "close"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			deadline := time.Now().Add(-time.Second)
			if mode == "cancel" || mode == "abort" {
				deadline = time.Now().Add(time.Minute)
			}
			ss := &session{id: "upload", owner: "owner", draftID: "draft", ctx: ctx, cancel: cancel, state: stateProcessing, counted: true, deadline: deadline}
			s := &Service{cancel: cancel, sessions: map[string]*session{"upload": ss}, live: 1}
			sink := &importSink{}
			s.SetStateChangeSink(sink)
			if mode == "cancel" {
				cancel()
			}
			switch mode {
			case "close":
				s.Close()
			case "maintenance":
				s.expire()
			case "abort":
				if _, err := s.abort("owner", Request{UploadID: "upload", DraftID: "draft"}); err != nil {
					t.Fatal(err)
				}
			default:
				s.expireIfDue(ss)
			}
			s.expire()
			s.expireIfDue(ss)
			got := s.reply(ss)
			if sink.moved.Load() != 1 || sink.scope.Load() != "upload" || got.State != State(stateAborted) || got.Error == "" || s.live != 0 {
				t.Fatalf("notification=%d reply=%+v live=%d", sink.moved.Load(), got, s.live)
			}
			t.Logf("terminal=%s cause=%s scoped notifications=%d live=%d", got.State, got.Error, sink.moved.Load(), s.live)
		})
	}
}
