package message

// palace_context_sensitivity_test.go — the excerpt's credential spans, found
// on the uncut input, reach Palace explicitly on the call's ctx
// (seam.PalacePromptSensitivity), and an input longer than the scan is
// reported uncertain. Every credential is synthetic.

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const syntheticPromptKey = "sk-ant-api03-Vx7Kq9Lm2Np4Rs6Tu8Wy0Za1Bc3De5Fg7Hj9KlQuokka"

func TestPalacePromptSensitivityReachesPalace(t *testing.T) {
	var got seam.PalacePromptSensitivity
	var present bool
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.palaceTurnContext = palaceTurnContextFunc(func(ctx context.Context, _ seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
		got, present = seam.PalacePromptSensitivityFrom(ctx)
		return seam.PalaceTurnContext{}, nil
	})
	database := "owned_fixture"
	job := &dispatchJob{op: &opState{}, agentDefinition: &seam.StandingAgentDefinition{Database: &database}}
	job.cmd = promptCommand("rotate the pump key " + syntheticPromptKey + ` and password="Ochre-Gerbil-ζeta9" today`)
	job.cmd.ConversationID = "sensitivity"
	a.addAutomaticPalaceContext(context.Background(), job, &seam.DispatchRequest{})
	if !present || got.Uncertain || len(got.Spans) != 2 {
		t.Fatalf("Palace was handed %+v (present %v), want the two credential spans", got, present)
	}
	if !strings.Contains(got.Spans[0], "Quokka") || !strings.Contains(got.Spans[1], "Ochre-Gerbil-ζeta9") {
		t.Fatalf("spans = %q", got.Spans)
	}
}

func TestPalacePromptSensitivityCoversTheExcerptOnly(t *testing.T) {
	// A credential past the bound is not in the excerpt, so it is not handed
	// over either; one wholly inside is.
	input := "pump " + syntheticPromptKey + " " + strings.Repeat("o", palacePromptLimit) + " password=Grüße-Geheimnis-ß42Wombat"
	excerpt, truncated, s := palaceHumanPromptBounded(promptCommand(input))
	if !truncated || s.Uncertain || len(s.Spans) != 1 || s.Spans[0] != syntheticPromptKey || strings.Contains(excerpt, "Wombat") {
		t.Fatalf("spans %q uncertain %v truncated %v", s.Spans, s.Uncertain, truncated)
	}
	// Past the scan the excerpt's sensitivity is not settled.
	_, _, s = palaceHumanPromptBounded(promptCommand(strings.Repeat("o", palacePromptScanLimit+1)))
	if !s.Uncertain {
		t.Fatal("an input longer than the scan was not reported uncertain")
	}
	if _, _, s = palaceHumanPromptBounded(promptCommand(strings.Repeat("o", palacePromptScanLimit))); s.Uncertain {
		t.Fatal("an input the scan covered was reported uncertain")
	}
}
