package palacecontext

// whiff_outage_test.go — gormlin_bugs:545: chat turns during an embedder
// outage, wired as cmd/gormlin composes them (palace_recall.go,
// palace_turn_context.go), add one WARN for the query path, however many
// turns and recalls run: the recall query-embedding episode's. The whiff unit
// events and the context lines are INFO naming that owner. Fails on a07a5b834
// (one whiff unit WARN per turn). Through the production NewStoreWhiff the
// previous-turn (supplement) query of each turn, and of short follow-ups whose
// own query never runs, feeds that same episode: still one WARN per outage.

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines(part string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, line := range strings.Split(b.buf.String(), "\n") {
		if strings.Contains(line, part) {
			out = append(out, line)
		}
	}
	return out
}

func TestWhiffTurnsDuringEmbedderOutageAddOneWarn(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	_ = listener.Close()
	ctx, logs := context.Background(), &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := palace.Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: closed, Model: "test-embed:latest", TimeoutSeconds: 5})
	writer := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	if _, err := store.MutateMemory(writer, seam.PalaceMemoryMutation{CommandID: "seed", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "rendering pipeline notes", Content: "the rendering pipeline batches draw calls"}}); err != nil {
		t.Fatal(err)
	}
	authority := palace.NewAuthorityProjection(store, log)
	recall := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), authority, authority, log)
	service := New(nil, NewStoreWhiff(store, recall, log), log)
	for i := 0; i < 6; i++ {
		_, _ = service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Database: "main", ConversationID: "c1", Previous: restartTurn,
			Prompt: "check render_batch_queue before the review. How does the rendering pipeline batch its draw calls these days?"})
	}
	for _, prompt := range []string{"k", "1", "Go ahead.", "yes"} { // previous-turn query only
		_, _ = service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Database: "main", ConversationID: "c1", Previous: restartTurn, Prompt: prompt})
	}
	if len(logs.lines(`"failure_level":"supplement"`)) == 0 {
		t.Fatal("no previous-turn embedding request failed; the test proves nothing about the supplement query")
	}
	warns := logs.lines(`"level":"WARN"`)
	degraded := logs.lines(`"msg":"palace automatic context degraded"`)
	t.Logf("6 turns during the outage: %d WARN, %d degraded lines", len(warns), len(degraded))
	for i := 0; i < 3; i++ { // the recall tool during the same outage
		if _, err := recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
			RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 5}}); err != nil {
			t.Fatal(err)
		}
	}
	warns = logs.lines(`"level":"WARN"`)
	if len(degraded) != 6 || len(warns) != 1 || !strings.Contains(warns[0], `"msg":"recall_degraded"`) ||
		len(logs.lines(`"outage_warn_owner"`)) < 6 {
		t.Fatalf("6 chat turns during the outage: %d WARN (want 1), %d degraded lines (want 6):\n%s", len(warns), len(degraded), strings.Join(warns, "\n"))
	}
}
