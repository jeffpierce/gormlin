package readhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func jsonLogs(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	return slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), &logs
}

func onlyRecord(t *testing.T, logs *bytes.Buffer, kind string) map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["unit_kind"] == kind {
			out = append(out, rec)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%s records = %d, want 1:\n%s", kind, len(out), logs.String())
	}
	return out[0]
}

// Re-review (medium): a GET whose read the caller's context cancelled is a
// cancelled attempt, not a failed connection.
func TestCancelledBodyReadIsCancelled(t *testing.T) {
	log, logs := jsonLogs(t)
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"partial":`)
		w.(http.Flusher).Flush()
		<-release
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := Do(server.Client(), getRequest(t, ctx, server.URL), "test.cancelled")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	_, _ = resp.Body.Read(buf)
	cancel()
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	rec := onlyRecord(t, logs, UnitKindAttempt)
	cause, _ := rec["cause"].(map[string]any)
	if rec["outcome"] != string(seam.UnitOutcomeCancelled) || cause["phase"] != string(seam.PhaseCancellation) {
		t.Fatalf("cancelled read = %v cause=%v; want cancelled", rec["outcome"], cause)
	}
}

type failingClose struct{ io.Reader }

func (failingClose) Close() error { return errors.New("close failed (synthetic)") }

// Re-review (medium): a Close that fails on a partly read body is kept on the
// attempt's event rather than dropped.
func TestFailedCloseOfPartlyReadBodyIsKept(t *testing.T) {
	log, logs := jsonLogs(t)
	ctx, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: UnitKindAttempt})
	resp := &http.Response{StatusCode: http.StatusOK, Body: failingClose{strings.NewReader(`{"partial":true}`)}}
	holdUntilClose(ctx, unit, resp, "test.close")
	buf := make([]byte, 3)
	_, _ = resp.Body.Read(buf)
	if err := resp.Body.Close(); err == nil {
		t.Fatal("Close returned nil; want the body's own error")
	}
	rec := onlyRecord(t, logs, UnitKindAttempt)
	cause, _ := rec["cause"].(map[string]any)
	fields, _ := rec["fields"].(map[string]any)
	if cause["type"] != "body_close_failed" || fields["body_close_error"] == nil || fields["body_read_complete"] != false {
		t.Fatalf("close failure = cause %v fields %v; want it on the event", cause, fields)
	}
}
