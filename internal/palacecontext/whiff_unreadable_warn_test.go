package palacecontext

// whiff_unreadable_warn_test.go - w2miss review: a database whose snapshot
// will not decode, kept in the whiff's databases turn after turn, WARNs once
// (the whiff streak line, at its 3rd turn), never on every turn; it is read
// once per turn; and the first good read after repair is one INFO recovered
// on each line. On 228285bf9 the Store's "palace projection source" line
// WARNed on every turn and the fallback read the failing database twice.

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

func TestWhiffUnreadableDatabaseWarnsOnce(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	dir := t.TempDir()
	store, err := palace.Open(ctx, dir, "seed", log)
	if err != nil {
		t.Fatal(err)
	}
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"fixture:latest","digest":"sha256:%s"}]}`, strings.Repeat("b", 64))
		case "/api/show":
			fmt.Fprint(w, `{"model_info":{"fixture.context_length":8192}}`)
		case "/api/embed":
			fmt.Fprint(w, `{"model":"fixture:latest","embeddings":[[0.6,0.8,0,0]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ollama.Close)
	store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: ollama.URL, Model: "fixture:latest", KeepAlive: "5m", TimeoutSeconds: 30})
	for _, name := range []string{"main", "broken1", "broken2"} {
		if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + name, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "broken1.gob")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"broken1", "broken2"} { // neither snapshot decodes any more
		if err := os.WriteFile(filepath.Join(dir, name+".gob"), []byte("not a snapshot"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	whiff := NewStoreWhiff(store, palace.NewRecallService(store, nil, nil, nil, log), log)
	turn := func(estimate bool) []map[string]any {
		buf.Reset()
		if _, err := whiff.Whiff(ctx, WhiffRequest{ConversationID: "c", Primary: []string{"main", "broken1", "broken2"},
			Prompt: "why did the compositor stall", Estimate: estimate}); err != nil && ctx.Err() != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) == nil {
				out = append(out, entry)
			}
		}
		return out
	}
	count := func(entries []map[string]any, db, level, msg string, match func(map[string]any) bool) int {
		n := 0
		for _, e := range entries {
			if e["level"] == level && e["msg"] == msg && e["database"] == db && (match == nil || match(e)) {
				n++
			}
		}
		return n
	}
	unavailable := func(e map[string]any) bool { return e["outcome"] == "unavailable" }
	warnTurn := map[string]int{}
	for i := 1; i <= 5; i++ {
		estimate := i == 2 // the meter's estimate: never part of the streak
		entries := turn(estimate)
		for _, db := range []string{"broken1", "broken2"} {
			reads := 0
			for _, level := range []string{"DEBUG", "INFO", "WARN"} {
				reads += count(entries, db, level, "palace projection source", unavailable)
			}
			if reads != 1 {
				for _, e := range entries {
					t.Logf("%v %v %v %v", e["level"], e["msg"], e["database"], e["outcome"])
				}
				t.Fatalf("turn %d: %s was read %d times, want once", i, db, reads)
			}
			if n := count(entries, db, "WARN", "palace projection source", nil); n != 0 {
				t.Fatalf("turn %d: the Store WARNed %d times for %s, a failure the whiff streak owns", i, n, db)
			}
			warns := count(entries, db, "WARN", "palace whiff database read failed", nil)
			if estimate && (warns != 0 || count(entries, db, "DEBUG", "palace whiff database read failed", nil) != 1) {
				t.Fatalf("turn %d (estimate): want one DEBUG streak line and no WARN for %s", i, db)
			}
			if warns > 0 {
				if warnTurn[db] != 0 || warns != 1 {
					t.Fatalf("turn %d: a second WARN for %s (first at turn %d, %d now)", i, db, warnTurn[db], warns)
				}
				warnTurn[db] = i
			}
		}
	}
	if warnTurn["broken1"] != 4 || warnTurn["broken2"] != 4 { // the 3rd real turn: turn 2 was an estimate
		t.Fatalf("the one WARN per database came at turns %v, want 4 (the 3rd counted failure)", warnTurn)
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	entries := turn(false)
	recovered := func(e map[string]any) bool { return e["recovered"] == true }
	if count(entries, "broken1", "INFO", "palace whiff database recovered", recovered) != 1 ||
		count(entries, "broken1", "INFO", "palace projection source", recovered) != 1 {
		t.Fatal("after repair: want one INFO recovered for broken1 from the whiff streak and one from the Store")
	}
	for _, e := range entries {
		if e["level"] == "WARN" && (e["database"] == "broken1" || e["database"] == "broken2") {
			t.Fatalf("after repair: a WARN for a database already warned about: %v", e)
		}
	}
}
