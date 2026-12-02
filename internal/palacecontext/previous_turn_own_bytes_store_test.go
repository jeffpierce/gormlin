package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The whole turn through the production NewStoreWhiff over a real Store, with
// the embedder up and down: prompt 'k' (under minPromptBytes, so no own
// query) beside a previous turn whose query finds more than its share (its
// pipeline truncates), on a bootstrap turn swept across the 26 KiB bound.
// The own envelope minus the previous-turn section must equal the run with
// no previous turn byte for byte (w2ctx2 review a3: on b9b73c69c the previous
// query's Truncated/TruncatedCount reached the own whiffs_truncated and
// omitted_count, and its status the own whiff_status, and cost a stub).
func TestShortPromptBesidePreviousTurnKeepsTheOwnEnvelopeThroughTheStore(t *testing.T) {
	ctx := context.Background()
	boot, _ := loadBootstrapTurn(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One vector per input, as Ollama's /api/embed answers a batch.
		var req struct {
			Input json.RawMessage `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var inputs []string
		if json.Unmarshal(req.Input, &inputs) != nil {
			inputs = []string{""}
		}
		vectors := make([]string, len(inputs))
		for i := range vectors {
			vectors[i] = "[1,0]"
		}
		_, _ = fmt.Fprintf(w, `{"model":"fixture:latest","embeddings":[%s]}`, strings.Join(vectors, ","))
	}))
	defer up.Close()
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	down := closed.URL
	closed.Close()

	for _, embedder := range []struct{ name, url string }{{"up", up.URL}, {"down", down}} {
		store, err := palace.Open(ctx, t.TempDir(), "seed", slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: up.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 2})
		// More matches than the previous turn's share, so its pipeline truncates.
		// Each is embedded (the fixture embedder answers [1,0] for every
		// text), so the dense arm has a cohort and the query is not degraded.
		words := []string{"transient", "embed", "failure", "WARN", "retry", "streak", "demote", "clears"}
		for i := range 24 {
			memory, err := store.Set(ctx, "seed", seam.PalaceMemory{MemoryType: "note",
				Subject: fmt.Sprintf("%s %s rule %d", words[i%len(words)], words[(i+3)%len(words)], i),
				Content: fmt.Sprintf("A %s that clears on retry is not a WARN; count a %s (note %d).", words[(i+1)%len(words)], words[(i+5)%len(words)], i)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("seed-%d", i), Database: "seed", MemoryID: memory.ID}); err != nil {
				t.Fatal(err)
			}
		}
		store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: embedder.url, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 2})
		run := func(b seam.PalaceBootstrapResponse, previous seam.PalacePreviousTurn) (seam.PalaceTurnContext, map[string]any) {
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			authority := palace.NewAuthorityProjection(store, log)
			recall := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), authority, authority, log)
			service := New(fixedBootstrap(b), NewStoreWhiff(store, recall, log), log)
			out, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
				ConversationID: "own-bytes-store", Database: "seed", Bootstrap: true, Prompt: "k", Previous: previous})
			if err != nil {
				t.Fatalf("%s: %v", embedder.name, err)
			}
			if len(out.Text) > seam.PalaceTurnContextBootstrapMaxBytes {
				t.Fatalf("%s: %d B over the bound", embedder.name, len(out.Text))
			}
			var receipt map[string]any
			for _, record := range logRecords(t, &logs) {
				if record["msg"] == "palace automatic whiff receipt" {
					receipt = record
				}
			}
			return out, receipt
		}
		sent := false
		for pad := 0; pad < 14000; pad += 233 {
			b := boot
			handoff := *boot.Handoff
			handoff.Content += strings.Repeat("x", pad)
			b.Handoff = &handoff
			alone, _ := run(b, seam.PalacePreviousTurn{})
			beside, receipt := run(b, restartTurn)
			own, with := envelopeKeys(t, alone.Text), envelopeKeys(t, beside.Text)
			for _, key := range previousTurnKeys {
				delete(with, key)
			}
			if !maps.EqualFunc(own, with, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
				t.Fatalf("embedder %s pad %d: the previous-turn query changed the own envelope\nalone:  %s\nbeside: %s",
					embedder.name, pad, ownFields(own), ownFields(with))
			}
			if receipt == nil || receipt["context_used"] != true {
				t.Fatalf("embedder %s pad %d: the previous-turn query did not run; the test proves nothing", embedder.name, pad)
			}
			cause, _ := receipt["context_degraded_cause"].(string)
			switch embedder.name {
			case "up":
				// It found more than its share: its pipeline truncated.
				if cause != "" || receipt["context_considered"] == float64(0) || receipt["context_dropped_share"] == float64(0) {
					t.Fatalf("pad %d: the previous-turn query did not run whole and over its share: %v", pad, receipt)
				}
				sent = sent || beside.PreviousTurnWhiffCount > 0
			case "down":
				if cause == "" {
					t.Fatalf("pad %d: the previous-turn query did not degrade with the embedder down: %v", pad, receipt)
				}
				sent = sent || strings.Contains(beside.Text, `"previous_turn_whiff_status":"degraded"`)
			}
		}
		if !sent {
			t.Fatalf("embedder %s: the previous-turn section never reached the model", embedder.name)
		}
		store.Close()
	}
}
