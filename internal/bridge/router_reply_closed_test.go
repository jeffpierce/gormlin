package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type replyChannelFailure struct{ err error }

func (f replyChannelFailure) PostToPage(seam.ModuleName, string, any) error { return f.err }
func (replyChannelFailure) OnPageMessage(func(string, json.RawMessage))     {}

func TestReplyAfterPageCloseIsObservedWithoutErrorNoise(t *testing.T) {
	for _, tc := range []struct {
		name, wantLevel, wantMessage string
		err                          error
	}{
		{"closed", "DEBUG", "bridge.page_closed", fmt.Errorf("retired: %w", io.ErrClosedPipe)},
		{"live failure", "ERROR", "bridge: post failed", errors.New("transport failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			r := &Router{ch: replyChannelFailure{err: tc.err},
				log: slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))}
			r.post("reply", struct{}{}, "corr")
			got := output.String()
			if !strings.Contains(got, "level="+tc.wantLevel) || !strings.Contains(got, tc.wantMessage) ||
				(tc.wantLevel == "DEBUG" && (!strings.Contains(got, "decision=page_closed") || !strings.Contains(got, "cause=io.ErrClosedPipe"))) {
				t.Fatalf("unexpected post receipt: %s", got)
			}
		})
	}
}
