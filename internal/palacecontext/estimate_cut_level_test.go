package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// w2fix D4: the context meter's estimate sends nothing, so a handoff it would
// cut is DEBUG there; the ERROR belongs to the real request alone.
func TestEstimateHandoffCutIsDebugNotError(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	handoff := *boot.Handoff
	handoff.Content = strings.Repeat("x", 27000)
	boot.Handoff = &handoff
	for _, estimate := range []bool{true, false} {
		var logs bytes.Buffer
		service := New(fixedBootstrap(boot), ScopedWhiffFunc(func(context.Context, WhiffRequest) (WhiffResult, error) {
			return WhiffResult{WhiffPayload: palace.WhiffPayload{Hits: hits}}, nil
		}), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		if _, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "estimate-turn", Database: "prime", Bootstrap: true, Prompt: "I like Option C.", Estimate: estimate}); err != nil {
			t.Fatal(err)
		}
		levels := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) == nil {
				msg, _ := entry["msg"].(string)
				levels[msg], _ = entry["level"].(string)
			}
		}
		cut, prepared := levels["palace automatic context cut the handoff"], levels["palace automatic context prepared"]
		wantCut, wantPrepared := "ERROR", "INFO"
		if estimate {
			wantCut, wantPrepared = "DEBUG", "DEBUG"
		}
		if cut != wantCut || prepared != wantPrepared {
			t.Fatalf("estimate=%v: handoff cut at %q (want %s), prepared at %q (want %s)", estimate, cut, wantCut, prepared, wantPrepared)
		}
	}
}
