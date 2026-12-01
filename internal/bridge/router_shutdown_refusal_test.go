package bridge

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouterTypesOnlyTerminalShutdownRefusal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		close      func(*Lanes)
		wantDetail string
	}{
		{name: "declined close", close: (*Lanes).BeginReversibleClose},
		{name: "host shutdown", close: func(l *Lanes) { l.Retire() }, wantDetail: seam.HostShutdownCauseType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lanes := NewLanes(nil)
			defer func() { _ = lanes.Close(context.Background()) }()
			tc.close(lanes)
			channel := &fakePageChannel{}
			router := &Router{ch: channel, log: slog.New(slog.NewTextHandler(testDiscard{}, nil))}
			router.handleEnvelope(Envelope{CorrelationID: "close-refusal", Kind: KindQuery, SchemaVersion: "query.test.v1"}, Deps{Lanes: lanes})
			posts := channel.snapshot()
			if len(posts) != 1 {
				t.Fatalf("posts = %d, want 1", len(posts))
			}
			payload, ok := posts[0].payload.(errorPayload)
			if !ok {
				t.Fatalf("payload type = %T, want errorPayload", posts[0].payload)
			}
			if payload.Error.Code != seam.CodeCancelled || payload.Payload.CauseDetail != tc.wantDetail {
				t.Fatalf("reply = code %q detail %q, want code %q detail %q", payload.Error.Code, payload.Payload.CauseDetail, seam.CodeCancelled, tc.wantDetail)
			}
		})
	}
}

type testDiscard struct{}

func (testDiscard) Write(p []byte) (int, error) { return len(p), nil }
