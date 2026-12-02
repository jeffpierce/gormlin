package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// w2ctx2 review C2 residual: with the embedder down, a follow-up whose own
// query never embeds (a control word the gate declines, or '1' too short for
// one) logged 1 WARN ('palace embedding request') or 3 (plus unit.end and
// 'palace automatic context degraded') per turn on e1029702a, where 438aa4c41
// logged none. Through the production NewStoreWhiff over a real Store pointed
// at a closed port, such a turn now logs no WARN of its own, and its previous-turn
// degradation is on the prepared line and in the model-facing
// previous_turn_whiff_status, never in the own whiff_status/whiff_cause
// (w2ctx2 review a3: those bytes could cut a stub at the bound). Its failed
// embedding still feeds wave 2's shared outage episode (recall_degraded, one
// WARN per outage, gormlin_bugs:545): the first such turn of the outage pages
// once with that WARN, and no turn after it adds any.
func TestPreviousTurnOutagePagesOncePerOutageAndTellsTheModel(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close()

	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := palace.Open(ctx, t.TempDir(), "seed", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Set(ctx, "seed", seam.PalaceMemory{MemoryType: "note", Subject: "transient embed failure WARN streak rule",
		Content: "A failure that clears itself on retry is not a WARN; count a streak."}); err != nil {
		t.Fatal(err)
	}
	store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: url, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 2})
	recall := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), nil, nil, log)
	service := New(nil, NewStoreWhiff(store, recall, log), log)

	episodeWarns := 0
	for i, prompt := range []string{"Go ahead.", "yes", "1", "k", "Yes, perfect."} {
		logs.Reset()
		out, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
			ConversationID: "c-" + seam.OpaqueID(prompt), Database: "seed", Prompt: prompt, Previous: restartTurn})
		if err != nil {
			t.Fatalf("%q: the previous turn's outage failed the turn: %v", prompt, err)
		}
		var prepared map[string]any
		requests := 0
		for _, record := range logRecords(t, &logs) {
			if record["level"] == "WARN" && record["msg"] == "recall_degraded" && i == 0 {
				episodeWarns++ // the outage's one page, from the shared episode
				if record["discovered_by"] != "previous_turn_query" {
					t.Errorf("%q: the outage WARN does not say the previous-turn query saw it: %v", prompt, record)
				}
			} else if record["level"] == "WARN" || record["level"] == "ERROR" {
				t.Errorf("%q: %s %q: %v", prompt, record["level"], record["msg"], record)
			}
			switch record["msg"] {
			case "palace automatic context prepared":
				prepared = record
			case "palace embedding request":
				requests++
				if record["failure_level"] != "supplement" {
					t.Errorf("%q: embedding request not marked supplement: %v", prompt, record)
				}
			}
		}
		if requests == 0 {
			t.Fatalf("%q: the previous-turn query made no embedding request; the test proves nothing", prompt)
		}
		if prepared == nil || prepared["level"] != "INFO" || prepared["previous_turn_degraded_cause"] == "" {
			t.Fatalf("%q: prepared line lacks the previous-turn degradation: %v", prompt, prepared)
		}
		var envelope contextEnvelope
		if err := json.Unmarshal([]byte(out.Text), &envelope); err != nil {
			t.Fatalf("%q: no context reached the model: %v %q", prompt, err, out.Text)
		}
		if envelope.PreviousTurnWhiffStatus != "degraded" || envelope.PreviousTurnWhiffCause == "" ||
			envelope.WhiffStatus == "degraded" || strings.HasPrefix(envelope.WhiffCause, "previous_turn_") {
			t.Fatalf("%q: model told whiff_status=%q whiff_cause=%q previous_turn_whiff_status=%q previous_turn_whiff_cause=%q", prompt,
				envelope.WhiffStatus, envelope.WhiffCause, envelope.PreviousTurnWhiffStatus, envelope.PreviousTurnWhiffCause)
		}
	}
	if episodeWarns != 1 {
		t.Fatalf("an outage seen only by previous-turn queries paged %d times through the shared recall episode, want 1", episodeWarns)
	}
}
