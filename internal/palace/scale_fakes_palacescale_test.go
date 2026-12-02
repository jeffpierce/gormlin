//go:build palacescale

package palace_test

// scale_fakes: the local embedder (an httptest Ollama /api/embed answering
// with scaleVector after a fixed latency) and the log watcher that tells the
// harness when the product logged an embedding commit, so nothing polls the
// Store to find out.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

const scaleModel = "scale-embed-1024"

type scaleEmbedder struct {
	server  *httptest.Server
	latency time.Duration
	calls   atomic.Int64
}

func startScaleEmbedder(latency time.Duration) *scaleEmbedder {
	e := &scaleEmbedder{latency: latency}
	e.server = httptest.NewServer(http.HandlerFunc(e.serve))
	return e
}

func (e *scaleEmbedder) config() palace.EmbeddingConfig {
	return palace.EmbeddingConfig{OllamaURL: e.server.URL, Model: scaleModel, KeepAlive: "5m", TimeoutSeconds: 600}
}

func (e *scaleEmbedder) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/embed" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var inputs []string
	var one string
	if json.Unmarshal(req.Input, &one) == nil {
		inputs = []string{one}
	} else if err := json.Unmarshal(req.Input, &inputs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	time.Sleep(e.latency)
	e.calls.Add(1)
	reply := struct {
		Model           string      `json:"model"`
		Embeddings      [][]float32 `json:"embeddings"`
		TotalDuration   int64       `json:"total_duration"`
		PromptEvalCount int64       `json:"prompt_eval_count"`
	}{Model: req.Model, TotalDuration: e.latency.Nanoseconds()}
	for _, input := range inputs {
		reply.Embeddings = append(reply.Embeddings, scaleVector(input))
		reply.PromptEvalCount += int64(len(input) / 4)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// scaleEvent is one watched product log record.
type scaleEvent struct {
	at      time.Time
	msg     string
	outcome string
	id      int64
	// similarity projection receipts only: operation, duration_ms, affected_sources
	op       string
	ms       float64
	affected int64
}

// scaleWatch keeps the watched records in order; marks are indexes into it.
type scaleWatch struct {
	mu     sync.Mutex
	events []scaleEvent
}

const (
	scaleMsgEmbed = "palace semantic embed"        // embedAttempt's commit receipt (outcome applied)
	scaleMsgAuto  = "palace automatic embedding"   // runAuto's settle receipt (outcome indexed)
	scaleMsgSim   = "palace similarity projection" // rebuildAttempt's full or incremental receipt (outcome ok)
)

func (w *scaleWatch) mark() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.events)
}

// waitFor returns the first record after mark with msg, id (0 = any) and
// outcome, waiting up to timeout.
func (w *scaleWatch) waitFor(mark int, msg string, id int64, outcome string, timeout time.Duration) (scaleEvent, bool) {
	deadline := time.Now().Add(timeout)
	for {
		w.mu.Lock()
		for _, ev := range w.events[min(mark, len(w.events)):] {
			if ev.msg == msg && (id == 0 || ev.id == id) && ev.outcome == outcome {
				w.mu.Unlock()
				return ev, true
			}
		}
		w.mu.Unlock()
		if time.Now().After(deadline) {
			return scaleEvent{}, false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (w *scaleWatch) since(mark int, msg, outcome string) []scaleEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []scaleEvent
	for _, ev := range w.events[min(mark, len(w.events)):] {
		if ev.msg == msg && ev.outcome == outcome {
			out = append(out, ev)
		}
	}
	return out
}

// scaleHandler writes every record to the inner JSON handler (the run's log
// file) and copies the watched ones into the watch.
type scaleHandler struct {
	inner slog.Handler
	watch *scaleWatch
}

func (h scaleHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h scaleHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == scaleMsgEmbed || r.Message == scaleMsgAuto || r.Message == scaleMsgSim {
		ev := scaleEvent{at: time.Now(), msg: r.Message}
		r.Attrs(func(a slog.Attr) bool {
			switch {
			case a.Key == "memory_id" && a.Value.Kind() == slog.KindInt64:
				ev.id = a.Value.Int64()
			case a.Key == "outcome":
				ev.outcome = a.Value.String()
			case a.Key == "operation":
				ev.op = a.Value.String()
			case a.Key == "duration_ms" && a.Value.Kind() == slog.KindInt64:
				ev.ms = float64(a.Value.Int64())
			case a.Key == "affected_sources" && a.Value.Kind() == slog.KindInt64:
				ev.affected = a.Value.Int64()
			}
			return true
		})
		h.watch.mu.Lock()
		h.watch.events = append(h.watch.events, ev)
		h.watch.mu.Unlock()
	}
	return h.inner.Handle(ctx, r)
}

func (h scaleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return scaleHandler{inner: h.inner.WithAttrs(attrs), watch: h.watch}
}

func (h scaleHandler) WithGroup(name string) slog.Handler {
	return scaleHandler{inner: h.inner.WithGroup(name), watch: h.watch}
}
