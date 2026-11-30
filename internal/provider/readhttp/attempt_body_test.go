package readhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attemptRecordsVia runs one GET (its units write through the default logger,
// here a JSON one), closes the body after read, and returns the attempt
// records the logger wrote.
func attemptRecordsVia(t *testing.T, handler http.HandlerFunc, read func(io.Reader)) []map[string]any {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, parent := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: "test.parent"})
	resp, err := Do(server.Client(), getRequest(t, ctx, server.URL), "test.held")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), UnitKindAttempt) {
		t.Fatalf("the answered attempt was written before its body was read:\n%s", logs.String())
	}
	read(resp.Body)
	resp.Body.Close()
	var perr error
	parent.End(&perr)
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["unit_kind"] == UnitKindAttempt {
			out = append(out, rec)
		}
	}
	if len(out) != 1 {
		t.Fatalf("attempt records = %d, want 1:\n%s", len(out), logs.String())
	}
	return out
}

// Finding 3: a GET 401 is the origin declining the read (refused, with a
// cause), settled once the caller has read the body.
func TestGet401IsRefusedAfterTheBodyIsRead(t *testing.T) {
	rec := attemptRecordsVia(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"bad key"}`)
	}, func(r io.Reader) { _, _ = io.ReadAll(r) })[0]
	fields, _ := rec["fields"].(map[string]any)
	cause, _ := rec["cause"].(map[string]any)
	if rec["outcome"] != string(seam.UnitOutcomeRefused) || cause["type"] != "unauthorized" ||
		fields["body_bytes"] != float64(19) || fields["body_read_complete"] != true {
		t.Fatalf("401 attempt = %v cause=%v fields=%v", rec["outcome"], cause, fields)
	}
}

// Finding 3: a body that breaks mid-read fails the attempt that answered.
func TestBodyReadFailureFailsTheAnsweredAttempt(t *testing.T) {
	rec := attemptRecordsVia(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"partial":`)
	}, func(r io.Reader) { _, _ = io.ReadAll(r) })[0]
	cause, _ := rec["cause"].(map[string]any)
	if rec["outcome"] != string(seam.UnitOutcomeFailed) || cause["type"] != "body_read_failed" || rec["level"] != "ERROR" {
		t.Fatalf("broken body attempt = %v at %v cause=%v", rec["outcome"], rec["level"], cause)
	}
}

// A 200 read to the end completes, with its byte count.
func TestAnswered200CompletesWithBodyBytes(t *testing.T) {
	rec := attemptRecordsVia(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, func(r io.Reader) { _, _ = io.ReadAll(r) })[0]
	fields, _ := rec["fields"].(map[string]any)
	if rec["outcome"] != string(seam.UnitOutcomeCompleted) || rec["cause"] != nil || fields["body_bytes"] != float64(2) {
		t.Fatalf("200 attempt = %v cause=%v fields=%v", rec["outcome"], rec["cause"], fields)
	}
}
