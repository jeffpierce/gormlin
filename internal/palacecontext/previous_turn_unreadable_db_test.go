package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// w2ctx2 review a5: with one routed Palace database unreadable, the
// previous-turn query logged the Store's 'palace projection source' WARN
// (op=projection_acquire_set) once per follow-up turn - 'k', '1', 'Go ahead.'
// and 'yes' went from 0 to 1 WARN per turn against 438aa4c41. The Store logs
// with its own logger, which warnAsInfo cannot reach. Wired as production
// (Store, authority projection, recall service and NewStoreWhiff all on one
// logger), a turn beside a previous turn must log exactly the WARNs the same
// turn logs alone, with the embedder up and down; the previous query's failed
// acquire is still logged with failure_level=supplement, at INFO or, as a
// repeat of the same cause, at DEBUG with its count (w2miss
// projection_unreadable.go).
func warnRecords(records []map[string]any) (out []map[string]any) {
	for _, record := range records {
		if record["level"] == "WARN" || record["level"] == "ERROR" {
			out = append(out, record)
		}
	}
	return out
}

func TestPreviousTurnQueryAddsNoWarnForAnUnreadableDatabase(t *testing.T) {
	ctx := context.Background()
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
		_, _ = fmt.Fprintf(w, `{"model":"fixture:latest","embeddings":[%s]}`, strings.TrimSuffix(strings.Repeat("[1,0],", len(inputs)), ","))
	}))
	defer up.Close()
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	down := closed.URL
	closed.Close()

	for _, embedder := range []struct{ name, url string }{{"up", up.URL}, {"down", down}} {
		dir := t.TempDir()
		seed := func() *palace.Store {
			store, err := palace.Open(ctx, dir, "seed", slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-broken", Name: "broken"}); err != nil {
				t.Fatal(err)
			}
			for _, database := range []string{"seed", "broken"} {
				if _, err := store.Set(ctx, database, seam.PalaceMemory{MemoryType: "note",
					Subject: "transient embed failure", Content: "A bufio.Scanner failure that clears on retry is not a WARN."}); err != nil {
					t.Fatal(err)
				}
			}
			return store
		}
		seed().Close()
		if err := os.WriteFile(filepath.Join(dir, "broken.gob"), []byte("not a gob"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dir, "broken.gob.wal"))

		var logs bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		store, err := palace.Open(ctx, dir, "seed", log)
		if err != nil {
			t.Fatal(err)
		}
		store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: embedder.url, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 2})
		authority := palace.NewAuthorityProjection(store, log)
		recall := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), authority, authority, log)
		whiff := NewStoreWhiff(store, recall, log)

		warns := func(req WhiffRequest) (int, []map[string]any) {
			_, _ = whiff.Whiff(ctx, req)
			records := logRecords(t, &logs)
			count := 0
			for _, record := range records {
				if record["level"] == "WARN" || record["level"] == "ERROR" {
					count++
				}
			}
			return count, records
		}
		previous := "the transient embed failure in bufio.Scanner keeps showing up as a WARN, is that right? ... Want me to fix it?"
		base := WhiffRequest{ConversationID: "unreadable-db", Primary: []string{"seed", "broken"}}
		_, _ = warns(base) // first acquires are news; steady state from here
		// So is an embedder outage: its one WARN is the shared recall episode's,
		// whichever query sees it first (previous_turn_outage_test.go). A
		// previous-turn-only read leaves the per-database streaks alone
		// (streakUncounted), so the own-query turns below are its 1st and 2nd.
		news := base
		news.ContextQuery, news.ContextBytes, news.ContextSource = previous, len(previous), "turn"
		_, _ = warns(news)
		for _, prompt := range []string{"", "transient embed failure retry"} {
			alone := base
			alone.Prompt = prompt
			beside := alone
			beside.ContextQuery, beside.ContextBytes, beside.ContextSource = previous, len(previous), "turn"
			want, own := warns(alone)
			got, records := warns(beside)
			// With the embedder down the own query stops at segmentation, before
			// any acquire; its only WARN was the outage's, paged above.
			if prompt != "" && want == 0 && embedder.name == "up" {
				t.Fatalf("embedder %s: the own query's failed acquire no longer warns; only the supplement's is quiet\n%v", embedder.name, own)
			}
			if got != want {
				t.Fatalf("embedder %s prompt %q: the previous-turn query added WARNs: alone %d, beside %d\nalone: %v\nbeside: %v", embedder.name, prompt, want, got, warnRecords(own), warnRecords(records))
			}
			quiet := false
			for _, record := range records {
				if record["msg"] == "palace projection source" && record["outcome"] == "unavailable" &&
					record["failure_level"] == "supplement" && (record["level"] == "INFO" || record["level"] == "DEBUG") && record["database"] == "broken" {
					quiet = true
				}
			}
			if !quiet {
				t.Fatalf("embedder %s prompt %q: the previous query's failed acquire was not logged at INFO as a supplement's:\n%v", embedder.name, prompt, records)
			}
		}
		store.Close()
	}
}
