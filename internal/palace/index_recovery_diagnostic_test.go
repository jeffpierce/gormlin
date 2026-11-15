package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestIndexRecordedReplayDiagnostic(t *testing.T) {
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	deny := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network denied in index recovery diagnostic fixture")
	}}
	http.DefaultTransport, http.DefaultClient = deny, &http.Client{Transport: deny}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	ctx := context.Background()
	var logs bytes.Buffer
	store, err := Open(ctx, t.TempDir(), "prime", slog.New(slog.NewJSONHandler(&logs, nil)))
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
	candidate.IndexRuns["run"] = indexRun{RunID: "run", CommandID: "start", Database: "prime", Archive: "active", Mode: "missing", State: indexStateStopping, Attempt: 2, Revision: 5, Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	candidate.IndexControlReplay["control"] = indexControlRecord{Database: "prime", RunID: "run", Action: "stop", ExpectedAttempt: 1, AppliedAttempt: 2}
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	called := 0
	svc := &IndexService{store: store, active: map[string]*indexWorkerHandle{"prime": {runID: "run", attempt: 2, cancel: func() { called++ }}}}
	control := seam.PalaceIndexControl{Database: "prime", RunID: "run", CommandID: "control", Action: "stop", ExpectedAttempt: 1}
	req := seam.PalaceIndexRecordedReplay{Database: "prime", RunID: "run", Record: seam.PalaceIndexRecordedCommand{RunID: "run", Control: &control, AppliedAttempt: 2}}
	check := func(want, state string) {
		t.Helper()
		var log map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &log); err != nil {
			t.Fatalf("invalid diagnostic %q: %v", logs.String(), err)
		}
		for key, value := range map[string]any{"module": "palace", "operation": "index_recovery_replay", "command_id": "control", "database": "prime", "run_id": "run", "request_action": "stop", "observed_state": state, "outcome": "replayed_observation", "cancel_disposition": want, "observed_attempt": float64(1), "applied_attempt": float64(2), "current_attempt": float64(2)} {
			if log[key] != value {
				t.Errorf("diagnostic %s=%v, want %v", key, log[key], value)
			}
		}
		if _, ok := log["principal"]; ok {
			t.Error("diagnostic invented original caller")
		}
	}
	logs.Reset()
	if _, err := svc.ReplayRecordedIndexCommand(ctx, req); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("cancel calls = %d", called)
	}
	check("requested", "stopping")
	logs.Reset()
	svc.active = nil
	if _, err := svc.ReplayRecordedIndexCommand(ctx, req); err != nil {
		t.Fatal(err)
	}
	check("no_matching_owner", "stopping")
	store.mu.Lock()
	engine, err = store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate = cloneSnapshot(engine)
	run := candidate.IndexRuns["run"]
	run.State = indexStateStopped
	candidate.IndexRuns["run"] = run
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if _, err := svc.ReplayRecordedIndexCommand(ctx, req); err != nil {
		t.Fatal(err)
	}
	check("not_needed", "stopped")
	logs.Reset()
	start := seam.PalaceIndexStart{CommandID: "start", Database: "prime", Archive: "active", Mode: "missing"}
	if _, err := svc.ReplayRecordedIndexCommand(ctx, seam.PalaceIndexRecordedReplay{Database: "prime", RunID: "run", Record: seam.PalaceIndexRecordedCommand{RunID: "run", Start: &start}}); err != nil {
		t.Fatal(err)
	}
	var startLog map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &startLog); err != nil {
		t.Fatal(err)
	}
	if startLog["command_id"] != "start" || startLog["request_action"] != "start" || startLog["cancel_disposition"] != "not_applicable" {
		t.Fatalf("start diagnostic: %+v", startLog)
	}
	if _, ok := startLog["observed_attempt"]; ok {
		t.Fatal("start diagnostic invented a control observation")
	}
	store.mu.Lock()
	engine, err = store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate = cloneSnapshot(engine)
	candidate.IndexControlReplay["unsafe\ncommand"] = candidate.IndexControlReplay["control"]
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	unsafe := control
	unsafe.CommandID = "unsafe\ncommand"
	unsafeReq := req
	unsafeReq.Record.Control = &unsafe
	logs.Reset()
	if _, err := svc.ReplayRecordedIndexCommand(ctx, unsafeReq); err != nil {
		t.Fatal(err)
	}
	var safeLog map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &safeLog); err != nil {
		t.Fatal(err)
	}
	if safeLog["command_id"] != "[invalid]" {
		t.Fatalf("unsafe command ID diagnostic: %+v", safeLog)
	}
	logs.Reset()
	invalid := req
	invalid.Record.AppliedAttempt++
	if _, err := svc.ReplayRecordedIndexCommand(ctx, invalid); err == nil {
		t.Fatal("changed record replayed")
	}
	if logs.Len() != 0 {
		t.Fatalf("refusal claimed success: %s", logs.String())
	}
}
