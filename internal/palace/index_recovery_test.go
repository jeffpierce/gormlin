package palace

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestIndexRecordedRecovery(t *testing.T) {
	// This fixture cannot open a socket, even if a future implementation
	// accidentally adds a network dependency before constructing the Store.
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	deny := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network denied in index recovery fixture")
	}}
	http.DefaultTransport, http.DefaultClient = deny, &http.Client{Transport: deny}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns["legacy-run"] = indexRun{RunID: "legacy-run", CommandID: "start-id", Database: "prime", Archive: "active", Mode: "missing", State: indexStateStopped, Attempt: 2, Revision: 5, Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	for i := 0; i < 25; i++ {
		candidate.IndexControlReplay[fmt.Sprintf("ctl-%02d", i)] = indexControlRecord{Database: "prime", RunID: "legacy-run", Action: "stop", ExpectedAttempt: i + 1, AppliedAttempt: i + 1}
	}
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	svc := &IndexService{store: store}
	query := seam.PalaceIndexRecoveryQuery{Database: "prime", RunID: "legacy-run", Limit: 5}
	var selected seam.PalaceIndexRecordedCommand
	var selectedStart seam.PalaceIndexRecordedCommand
	seen := map[string]bool{}
	for {
		page, err := svc.ReadRecordedIndexCommands(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) > 5 || page.SnapshotToken == "" {
			t.Fatalf("invalid page: %+v", page)
		}
		for _, row := range page.Records {
			id := ""
			if row.Start != nil {
				id = row.Start.CommandID
				selectedStart = row
			}
			if row.Control != nil {
				id = row.Control.CommandID
				selected = row
			}
			if id == "" || seen[id] {
				t.Fatalf("duplicate or invalid command: %+v", row)
			}
			seen[id] = true
		}
		if page.NextCursor == "" {
			break
		}
		query.Cursor, query.SnapshotToken = page.NextCursor, page.SnapshotToken
	}
	if len(seen) != 26 || !seen["start-id"] {
		t.Fatalf("missing commands: %d", len(seen))
	}
	startRequest := seam.PalaceIndexRecordedReplay{Database: "prime", RunID: "legacy-run", Record: selectedStart}
	if result, err := svc.ReplayRecordedIndexCommand(ctx, startRequest); err != nil || result.RunID != "legacy-run" {
		t.Fatalf("legacy separate-ID start replay: %+v %v", result, err)
	}
	request := seam.PalaceIndexRecordedReplay{Database: "prime", RunID: "legacy-run", Record: selected}
	result, err := svc.ReplayRecordedIndexCommand(ctx, request)
	if err != nil || result.RunID != "legacy-run" || result.State != seam.PalaceIndexState(indexStateStopped) {
		t.Fatalf("recorded replay: %+v %v", result, err)
	}
	changed := request
	changed.Record.AppliedAttempt++
	if _, err = svc.ReplayRecordedIndexCommand(ctx, changed); err == nil {
		t.Fatal("changed applied attempt replayed")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = svc.ReplayRecordedIndexCommand(cancelled, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled replay: %v", err)
	}
	// Replacement/restore after a choice must never turn the stale selection
	// into an ordinary new control effect.
	store.mu.Lock()
	engine, err = store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate = cloneSnapshot(engine)
	delete(candidate.IndexControlReplay, selected.Control.CommandID)
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ReplayRecordedIndexCommand(ctx, request); err == nil {
		t.Fatal("missing selected record replayed")
	}
	if _, err = svc.ReadRecordedIndexCommands(ctx, query); err == nil {
		t.Fatal("changed snapshot accepted continuation")
	}
	store.mu.Lock()
	current, err := store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	unchanged := current.IndexRuns["legacy-run"]
	store.mu.Unlock()
	if unchanged.State != indexStateStopped || unchanged.Revision != 5 {
		t.Fatalf("missing replay changed run: %+v", unchanged)
	}
}
