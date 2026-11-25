package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type bootLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *bootLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *bootLog) lines(msg string) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(l.b.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// Boot, from the settle to the child assignments, never builds the jobs index
// when the saved active set is current; the build starts after publish, as
// 'boot_background', and the full child load runs behind it.
func TestBootReadsNoJobsIndexBeforePublish(t *testing.T) {
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"admission": seam.ChildAdmission{WorkOriginID: "origin-1", Child: seam.ConversationCoordinate{ConversationID: "child-conversation"}},
		"command":   map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []jobfiles.Job{
		{ID: "run-1", Kind: "command", State: jobfiles.StateRunning},
		{ID: "origin-1", Kind: "child", State: jobfiles.StateDone, Body: body},
		{ID: "old-1", Kind: "command", State: jobfiles.StateDone},
	} {
		if err := h.Jobs.Write(job); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Jobs.MarkInterrupted(); err != nil { // the previous boot opened the set
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	logs := &bootLog{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err = homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if stage, err := settleInterruptedJobs(h, true, log); err != nil {
		t.Fatalf("settle failed at %s: %v", stage, err)
	}
	store, err := openBootTranscriptStore(h, config.Config{DataRoot: root}, bootProfile{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := loadBootChildOrigins(store); err != nil {
		t.Fatal(err)
	}
	if _, err := goalstore.NewStore(h, nil, log).MarkInterruptedAtBoot(goalstore.PreviousExit{}); err != nil {
		t.Fatal(err)
	}
	if n := len(logs.lines("jobs index built")); n != 0 {
		t.Fatalf("%d jobs index builds before publish", n)
	}
	if n := len(logs.lines("conversation.child.admissions_loaded")); n != 1 {
		t.Fatalf("child admissions loaded %d times", n)
	}
	if line := logs.lines("jobs active set loaded"); len(line) != 1 || line[0]["source"] != "file" {
		t.Fatalf("active set not loaded from its file: %v", line)
	}

	// After publish.
	var wg sync.WaitGroup
	startBootBackgroundLoads(h.Jobs, store, log, &wg)
	wg.Wait()
	// One build per kind folder, all for the background load, and one full index.
	built := logs.lines("jobs index built")
	for _, line := range built {
		if line["trigger"] != "boot_background" {
			t.Fatalf("a kind build after publish was not the background load: %v", built)
		}
	}
	if full := logs.lines("jobs index built for every kind"); len(built) == 0 || len(full) != 1 || full[0]["trigger"] != "boot_background" {
		t.Fatalf("after publish the index was built %d times (%d full): %v", len(built), len(full), built)
	}
	if n := len(logs.lines("conversation.child.assignments_loaded")); n != 1 {
		t.Fatalf("full child load logged %d times", n)
	}
	if done := logs.lines("boot background stage done"); len(done) != 2 {
		t.Fatalf("background stages done: %v", done)
	}
}
