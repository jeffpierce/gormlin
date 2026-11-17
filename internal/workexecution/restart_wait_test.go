package workexecution

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// A restarted child held on an unchanged history arms no timer: the settler waits for the history to move.
// One whose backoff is still running is tried again at its time.
func TestRestartSettlerWaitsOnHistoryNotOnAClock(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := conversation.NewStore(h, log)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	e := &Executor{store: s, log: log, interval: time.Millisecond, ctx: ctx,
		readConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, nil }}
	seen := s.RetainedHistoryVersion()
	e.restart = restartBacklog{loaded: true, entries: []restartEntry{{seen: seen, retry: retryState{until: time.Now().Add(-time.Second), delay: 2 * time.Second}}}}
	if wait, finished := e.restartPass(ctx); finished || wait != 0 {
		t.Fatalf("a child held on an unchanged history: wait %v, finished %v; want no timer and not finished", wait, finished)
	}
	e.restart.entries[0].retry.until = time.Now().Add(300 * time.Millisecond)
	if wait, _ := e.restartPass(ctx); wait <= 0 || wait > 300*time.Millisecond {
		t.Fatalf("a child whose backoff is running: wait %v, want its remaining backoff", wait)
	}
}
