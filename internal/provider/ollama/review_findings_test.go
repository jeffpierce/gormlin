package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic values only: no record may carry the prompt text.
const reviewPrompt = "synthetic-ollama-prompt-4be0"

type failingUsage struct{}

func (failingUsage) BeforeEffect(context.Context, seam.UsageEffect) error { return nil }
func (failingUsage) Observe(context.Context, seam.UsageObservation) error {
	return errors.New("usage store write failed (synthetic)")
}

func loggedAttempt(t *testing.T, usage seam.UsageObserver, chat http.HandlerFunc) (map[string]any, string) {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter, req := fakeLocalOllamaLogged(t, chat, log)
	req.UsageObserver = usage
	_, _ = adapter.Dispatch(context.Background(), req, &ollamaTestSink{})
	var attempt map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == diag.UnitEventMessage && rec["unit_kind"] == UnitKindAttempt {
			if attempt != nil {
				t.Fatalf("more than one attempt record:\n%s", logs.String())
			}
			attempt = rec
		}
	}
	if attempt == nil {
		t.Fatalf("no attempt record:\n%s", logs.String())
	}
	return attempt, logs.String()
}

// Findings 1 and 4: Ollama's rejection text (which can echo the prompt) reaches
// no record, and a usage write that failed beside the rejection is kept on the
// attempt's event and marks it for an operator.
func TestRejectionKeepsUsageWriteFailureWithoutProviderText(t *testing.T) {
	rec, logs := loggedAttempt(t, failingUsage{}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"runner crashed while reading `+reviewPrompt+`"}`)
	})
	if strings.Contains(logs, reviewPrompt) {
		t.Fatalf("a record kept Ollama's text: %s", logs)
	}
	fields, _ := rec["fields"].(map[string]any)
	cause, _ := rec["cause"].(map[string]any)
	chain, _ := json.Marshal(cause["chain"])
	if fields["usage_observation_error"] != "usage store write failed (synthetic)" ||
		!strings.Contains(string(chain), "usage store write failed (synthetic)") || cause["source"] != "provider.ollama" {
		t.Fatalf("usage failure lost: fields=%v cause=%v", fields, cause)
	}
	if rec["outcome"] != "failed" || rec["level"] != "ERROR" {
		t.Fatalf("attempt = %v at %v", rec["outcome"], rec["level"])
	}
}

// A refused oversized input stays a refusal, but its lost usage record still
// reaches Recent problems (WARN) instead of being folded into the error text.
func TestRefusedOverflowKeepsUsageWriteFailure(t *testing.T) {
	rec, logs := loggedAttempt(t, failingUsage{}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = io.WriteString(w, `{"error":"input too long: `+reviewPrompt+`"}`)
	})
	if strings.Contains(logs, reviewPrompt) {
		t.Fatalf("a record kept Ollama's text: %s", logs)
	}
	fields, _ := rec["fields"].(map[string]any)
	if rec["outcome"] != "refused" || rec["level"] != "WARN" || fields["usage_observation_error"] == nil {
		t.Fatalf("attempt = %v at %v fields=%v", rec["outcome"], rec["level"], fields)
	}
}
