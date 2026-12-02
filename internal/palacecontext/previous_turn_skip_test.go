package palacecontext

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// w2ctx2 review a5 nit: when only the previous-turn query runs ('k' beside a
// previous turn), the prepared line read whiff_skip="" as if the own query had
// run. It names why the own query was skipped; a turn whose own query runs
// still reads "".
func TestPreviousOnlyTurnNamesWhyTheOwnQuerySkipped(t *testing.T) {
	for _, c := range []struct{ prompt, want string }{
		{"k", "own_query_skipped:short_prompt"},
		{"Yes, do it.", ""},
	} {
		var logs bytes.Buffer
		whiff := &fakeTurnWhiff{previous: hitsOf("gormlin:284")}
		service := New(nil, whiff, slog.New(slog.NewJSONHandler(&logs, nil)))
		if _, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "skip", Database: "prime", Prompt: c.prompt, Previous: restartTurn}); err != nil {
			t.Fatal(err)
		}
		prepared := logLine(logRecords(t, &logs), "palace automatic context prepared")
		if whiff.calls != 1 || whiff.last.ContextQuery == "" || prepared == nil || prepared["whiff_skip"] != c.want {
			t.Fatalf("%q: %d whiff calls, prepared %v; want whiff_skip %q", c.prompt, whiff.calls, prepared, c.want)
		}
	}
}
