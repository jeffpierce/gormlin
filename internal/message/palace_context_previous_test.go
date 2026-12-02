package message

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The whiff's previous-turn context is the last committed pair: the user
// message and the end of the assistant's text (tool turns skipped), with
// credential-shaped spans masked; a rolled-over successor's first entry is
// the handoff; a first turn has none.
func TestPalacePreviousTurnFromHistory(t *testing.T) {
	a := &Authority{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if got := a.palacePreviousTurn(context.Background(), log, slog.LevelInfo, seam.Transcript{}); got.QueryText() != "" {
		t.Fatalf("first turn produced context: %+v", got)
	}
	key := "sk-ant-api03-" + strings.Repeat("Vx9", 30)
	entry := seam.TranscriptEntry{Input: seam.TextContent("A or B, which is staler?"),
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Role: seam.WorkingTurnUser, Content: seam.TextContent("A or B, which is staler?")},
			{Role: seam.WorkingTurnAssistant, Content: seam.TextContent("Checking the projection. " + key)},
			{Role: seam.WorkingTurnUser, Content: seam.TextContent("tool result body")},
			{Role: seam.WorkingTurnAssistant, Content: seam.TextContent("Options: A) stored edges B) projection C) hybrid")},
		}}}
	got := a.palacePreviousTurn(context.Background(), log, slog.LevelInfo, seam.Transcript{Entries: []seam.TranscriptEntry{entry}})
	text := got.QueryText()
	if got.Source != seam.PalacePreviousSourceTurn || !strings.HasPrefix(text, "A or B") || !strings.HasSuffix(text, "C) hybrid") ||
		strings.Contains(text, "tool result body") || strings.Contains(text, key) {
		t.Fatalf("previous turn = %+v", got)
	}
	entry.Provenance = &seam.TranscriptProvenance{ProducerKind: rolloverProducerKind}
	if got := a.palacePreviousTurn(context.Background(), log, slog.LevelInfo, seam.Transcript{Entries: []seam.TranscriptEntry{entry}}); got.Source != seam.PalacePreviousSourceHandoff {
		t.Fatalf("rollover handoff entry source = %q", got.Source)
	}
}
