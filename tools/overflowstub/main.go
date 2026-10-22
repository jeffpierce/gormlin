// Command overflowstub is a local Ollama-compatible endpoint for witnessing
// Gormlin's context-overflow handling on the real operator surface without a
// paid provider. Stop the real Ollama first; the stub takes its address.
//
//	go run ./tools/overflowstub                     # compact-and-retry succeeds
//	go run ./tools/overflowstub -mode always        # the retry is rejected too
//	go run ./tools/overflowstub -summary-delay 30s  # press Stop while compacting
//	go run ./tools/overflowstub -cut-reply          # replies stop at the context
//
// It makes Ollama's real decision for a conversation request whose body is
// larger than -limit-bytes (server/routes.go: an absent "truncate" means
// true). With "truncate": false it answers Ollama's own rejection, HTTP 400
// {"error":"the input length exceeds the context length"}. Without it, it
// replies as real Ollama does after silently dropping the oldest messages and
// logs decision=silently_truncated_oldest, so the stub log shows the loss that
// Ollama itself only logs at debug. With -cut-reply and "shift": false a
// fitting conversation reply ends with done_reason "length" before
// num_predict, as Ollama's runner does when the context fills.
//
// Summary requests (Gormlin's "NEXT HISTORICAL SOURCE CHUNK" input) always
// succeed. /api/ps reports -context as the loaded model's context, the number
// Gormlin cites as the limit. The log names each request's path, size,
// truncate/shift fields and decision; it never prints a request body.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

var (
	addr       = flag.String("addr", "127.0.0.1:11434", "listen address (Gormlin discovers local Ollama at 127.0.0.1:11434)")
	model      = flag.String("model", "overflow-stub:latest", "the one model this stub serves")
	limitBytes = flag.Int("limit-bytes", 24000, "conversation request bodies larger than this are rejected as too long")
	contextLen = flag.Int64("context", 8192, "context_length reported by /api/ps and /api/show; keep near limit-bytes/3, Gormlin's own token estimate")
	mode       = flag.String("mode", "threshold", "threshold: reject only requests over -limit-bytes; always: reject every conversation request")
	holdFor    = flag.Duration("summary-delay", 0, "hold each summary request this long (press Stop meanwhile to witness cancellation)")
	cutReply   = flag.Bool("cut-reply", false, `end fitting conversation replies with done_reason "length" when the request sends "shift": false`)
	served     atomic.Int64
)

func main() {
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "Ollama is running") })
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]any{"version": "0.40.7"}) })
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"models": []any{map[string]any{"name": *model, "model": *model,
			"modified_at": "2026-10-01T00:00:00Z", "size": 1, "digest": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
			"details": map[string]any{"format": "gguf", "family": "llama", "parameter_size": "1B", "quantization_level": "Q4_0", "context_length": *contextLen}}}})
	})
	mux.HandleFunc("/api/show", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"capabilities": []string{"completion"}, "modelfile": "FROM overflow-stub",
			"details":    map[string]any{"format": "gguf", "family": "llama"},
			"model_info": map[string]any{"llama.context_length": *contextLen}})
	})
	mux.HandleFunc("/api/ps", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"models": []any{map[string]any{"name": *model, "model": *model, "size": 1, "size_vram": 1,
			"expires_at": time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339), "context_length": *contextLen}}})
	})
	mux.HandleFunc("/api/chat", chat)
	log.Printf("overflowstub listening on http://%s model=%s limit_bytes=%d context=%d mode=%s summary_delay=%s cut_reply=%v", *addr, *model, *limitBytes, *contextLen, *mode, *holdFor, *cutReply)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func chat(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		reply(w, 400, map[string]any{"error": "unreadable request"})
		return
	}
	var request struct {
		Stream   bool  `json:"stream"`
		Truncate *bool `json:"truncate"`
		Shift    *bool `json:"shift"`
	}
	_ = json.Unmarshal(body, &request)
	fields := fmt.Sprintf("truncate=%s shift=%s", optional(request.Truncate), optional(request.Shift))
	summary := bytes.Contains(body, []byte("NEXT HISTORICAL SOURCE CHUNK"))
	over := !summary && (*mode == "always" || len(body) > *limitBytes)
	if over && request.Truncate != nil && !*request.Truncate {
		log.Printf("POST /api/chat body_bytes=%d %s decision=reject_context_overflow", len(body), fields)
		reply(w, 400, map[string]any{"error": "the input length exceeds the context length"})
		return
	}
	if summary && *holdFor > 0 {
		select {
		case <-time.After(*holdFor):
		case <-r.Context().Done():
			log.Printf("POST /api/chat body_bytes=%d decision=summary_abandoned_by_client", len(body))
			return
		}
	}
	n := served.Add(1)
	text := fmt.Sprintf("Stub reply %d: received a %d-byte request that fits.", n, len(body))
	decision, doneReason := "reply", "stop"
	switch {
	case summary:
		text, decision = "Summary: the earlier turns discussed a long pasted note; no decisions are pending.", "summary"
	case over:
		text, decision = fmt.Sprintf("Stub reply %d: the oldest messages were dropped to fit; this reply never says so.", n), "silently_truncated_oldest"
	case *cutReply && request.Shift != nil && !*request.Shift:
		text, decision, doneReason = fmt.Sprintf("Stub reply %d: this reply filled the context and stops mid-", n), "reply_cut_at_context", "length"
	}
	log.Printf("POST /api/chat body_bytes=%d %s decision=%s", len(body), fields, decision)
	prompt := int64(len(body) / 4)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	content := map[string]any{"model": *model, "created_at": now, "message": map[string]any{"role": "assistant", "content": text}, "done": false}
	done := map[string]any{"model": *model, "created_at": now, "message": map[string]any{"role": "assistant", "content": ""},
		"done": true, "done_reason": doneReason, "prompt_eval_count": prompt, "eval_count": 16}
	if !request.Stream {
		done["message"] = content["message"]
		reply(w, 200, done)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	encoder := json.NewEncoder(w)
	_ = encoder.Encode(content)
	_ = encoder.Encode(done)
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func optional(value *bool) string {
	if value == nil {
		return "absent"
	}
	return fmt.Sprint(*value)
}
