package palacecontext

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

type countingEmbedder struct {
	calls int
	err   error
}

func (e *countingEmbedder) Embed(string) ([]float32, error) {
	e.calls++
	return []float32{1}, e.err
}

func (e *countingEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	e.calls++
	return make([][]float32, len(texts)), e.err
}

// w2ctx review C2: with the embedder down, the previous-turn query makes no
// second embedding request (adedb8f64 made one per turn, each a WARN); with it
// up, the previous-turn query embeds as usual; and with no own embedding at
// all it is released when the own query ends.
func TestPreviousTurnEmbedderFollowsTheOwnOutcome(t *testing.T) {
	down := errors.New("embedding_unreachable")
	for _, tc := range []struct {
		name      string
		ownErr    error
		ownEmbeds bool
		wantCalls int
		wantErr   error
	}{
		{"embedder down", down, true, 1, down},
		{"embedder up", nil, true, 2, nil},
		{"own query never embedded", nil, false, 1, nil},
	} {
		inner := &countingEmbedder{err: tc.ownErr}
		outcome := newOwnEmbedOutcome()
		own, previous := ownEmbedder{inner, outcome}, afterOwnEmbedder{inner, outcome}
		if tc.ownEmbeds {
			_, _ = own.EmbedBatch(context.Background(), []string{"Fix it."})
		}
		outcome.settle(nil) // the own query ended
		_, err := previous.EmbedBatch(context.Background(), []string{"the previous turn"})
		if inner.calls != tc.wantCalls || !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: %d embedding requests (want %d), previous err %v (want %v)", tc.name, inner.calls, tc.wantCalls, err, tc.wantErr)
		}
	}
}

// The previous-turn pipeline's WARN lines are written at INFO; ERROR stays.
func TestWarnAsInfoKeepsErrors(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(warnAsInfo{slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})}).With("unit", "palace.whiff")
	log.Warn("unit.end")
	log.Error("broke")
	if out := logs.String(); !strings.Contains(out, "level=INFO msg=unit.end") || !strings.Contains(out, "level=ERROR msg=broke") || strings.Contains(out, "WARN") {
		t.Fatalf("levels: %s", out)
	}
}
