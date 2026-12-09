package webfetch

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

func TestLoadProgressLogsFetchID(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	w := loadWait{began: time.Now().Add(-loadProgressEvery), lastLog: time.Now().Add(-loadProgressEvery)}
	w.progress(context.Background(), "fetch-123", "https://news.example/story")

	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatalf("decode progress log: %v", err)
	}
	if record["msg"] != "web_fetch still loading" || record["fetch_id"] != "fetch-123" || record["host"] != "news.example" {
		t.Fatalf("progress log = %#v, want message, fetch_id, and host", record)
	}
}

func shortLoadWait(t *testing.T) {
	t.Helper()
	interval, after := loadProbeInterval, interactiveAfter
	loadProbeInterval, interactiveAfter = 5*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { loadProbeInterval, interactiveAfter = interval, after })
}

// What this shows (gormlin_bugs:362): a page whose load event never fires,
// but whose document is interactive with text, is read instead of hanging
// until someone stops the call. A page that has not committed a document
// still waits, and Stop still ends it with the cancellation it always had.
func TestFetchReadsAReadablePageWithoutItsLoadEvent(t *testing.T) {
	shortLoadWait(t)
	s := &fakeSession{events: make(chan Event), page: Page{URL: "https://news.example/story", Title: "Story",
		Text: "The article text is here.", DocumentReadyState: "interactive"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, f := run(ctx, s, "", "fetch-test", s.page.URL)
	if f != nil {
		t.Fatalf("readable page without a load event: %s", f.Error())
	}
	if !out.interactive || out.loads != 0 || out.extract.Text != "The article text is here." {
		t.Fatalf("outcome = interactive %v, loads %d, text %q", out.interactive, out.loads, out.extract.Text)
	}
	if time.Duration(out.loadMS)*time.Millisecond < interactiveAfter {
		t.Fatalf("read after %d ms, before the %s a load event is given", out.loadMS, interactiveAfter)
	}

	blank := &fakeSession{events: make(chan Event), page: Page{URL: "about:blank", DocumentReadyState: "complete"}}
	stopped, stop := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, stop)
	if _, f = run(stopped, blank, "", "fetch-test", "https://news.example/other"); f == nil || f.code != "ERR-WEB-FETCH-CANCELLED" {
		t.Fatalf("uncommitted page: failure %v, want ERR-WEB-FETCH-CANCELLED after Stop", f)
	}
}
