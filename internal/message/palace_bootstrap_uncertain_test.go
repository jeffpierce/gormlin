package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type unavailableBootstrapStore struct {
	*keyframeContextStore
	err error
}

func (s *unavailableBootstrapStore) ReadContextBootstrap(context.Context, seam.OpaqueID) (string, error) {
	return "", s.err
}

func TestPalaceBootstrapUncertaintyReportedWithoutSuppressingChat(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "unaffected", true: "unavailable"}[unavailable], func(t *testing.T) {
			store := &unavailableBootstrapStore{keyframeContextStore: &keyframeContextStore{}}
			if unavailable {
				store.err = errors.New("private disk detail")
			}
			var logs bytes.Buffer
			calls, notices := 0, 0
			a := &Authority{store: store, palaceTurnContext: palaceTurnContextFunc(func(_ context.Context, req seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
				calls++
				if req.Bootstrap == unavailable {
					t.Fatalf("bootstrap requested = %v", req.Bootstrap)
				}
				return seam.PalaceTurnContext{Text: "available context"}, nil
			})}
			text := a.automaticPalaceText(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)), palaceTurn{fresh: true, cmd: seam.SendCommand{ConversationID: "test"}, whiffIncomplete: func() { notices++ }}, false)
			if calls != 1 || !strings.Contains(text, "available context") {
				t.Fatalf("calls=%d text=%q", calls, text)
			}
			if unavailable != strings.Contains(text, `"bootstrap_cause":"rollover_evidence_unavailable"`) {
				t.Fatalf("incomplete marker: %q", text)
			}
			if unavailable != (notices == 1) || strings.Contains(text, "private disk detail") || strings.Contains(logs.String(), "private disk detail") {
				t.Fatalf("notices=%d text=%q logs=%q", notices, text, logs.String())
			}
		})
	}
}
