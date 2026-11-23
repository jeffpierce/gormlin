package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// The decision a boot makes from the previous session's marker: crash, clean
// shutdown, requested restart, and every unusable marker.
func TestPreviousExitFromMarker(t *testing.T) {
	cases := []struct {
		name                  string
		marker                exitMarker
		err                   error
		crashReported         bool
		known, clean, restart bool
		cause                 string
	}{
		{"clean shutdown", exitMarker{SessionID: "s1", State: exitStateClean, EndedBy: "shutdown"}, nil, false, true, true, false, "marker_clean"},
		{"requested restart", exitMarker{SessionID: "s1", State: exitStateClean, RestartRequested: true}, nil, false, true, true, true, "marker_clean"},
		{"still running means it died", exitMarker{SessionID: "s1", State: exitStateRunning}, nil, false, true, false, false, "marker_running_previous_session_died"},
		{"clean marker plus Go crash trace is not clean", exitMarker{SessionID: "s1", State: exitStateClean}, nil, true, true, false, false, "marker_clean"},
		{"missing", exitMarker{}, os.ErrNotExist, false, false, false, false, "marker_missing"},
		{"unreadable", exitMarker{}, errors.New("unexpected end of JSON input"), false, false, false, false, "marker_unreadable"},
		{"unknown state", exitMarker{State: "paused"}, nil, false, false, false, false, "marker_state_unknown"},
	}
	for _, c := range cases {
		got, cause := previousExitFromMarker(c.marker, c.err, c.crashReported)
		if got.Known != c.known || got.Clean != c.clean || got.RestartRequested != c.restart || cause != c.cause {
			t.Errorf("%s: got %+v cause %q", c.name, got, cause)
		}
	}
}

// The writer's life: running at boot, clean + restart on an accepted request, a
// declined restart back to running, and the final shutdown keeping a standing
// restart request. Each state is read back from disk the way the next boot does.
func TestExitMarkerLifecycle(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { activeExitMarker.Store(nil) })

	// Crash: the process wrote running and never wrote again.
	exit := beginExitMarker(log, dir, "s1", true, false)
	if exit.Known {
		t.Fatalf("first boot has no previous marker: %+v", exit)
	}
	read := func() exitMarker {
		m, err := readExitMarker(filepath.Join(dir, exitMarkerName))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := read(); m.State != exitStateRunning || m.SessionID != "s1" {
		t.Fatalf("after boot: %+v", m)
	}
	if exit := beginExitMarker(log, dir, "s2", true, false); !exit.Known || exit.Clean || exit.SessionID != "s1" {
		t.Fatalf("boot after a crash: %+v", exit)
	}

	// Restart requested, declined, requested again, then orderly shutdown.
	recordExitClean("restart_requested", true)
	if m := read(); m.State != exitStateClean || !m.RestartRequested {
		t.Fatalf("after restart request: %+v", m)
	}
	recordExitRunning()
	if m := read(); m.State != exitStateRunning || m.RestartRequested {
		t.Fatalf("after declined restart: %+v", m)
	}
	recordExitClean("restart_requested", true)
	recordExitClean("shutdown", false)
	if m := read(); m.State != exitStateClean || !m.RestartRequested || m.EndedBy != "shutdown" {
		t.Fatalf("after shutdown following a restart request: %+v", m)
	}
	recordExitRunning() // nothing may flip the file back after the final write
	if m := read(); m.State != exitStateClean {
		t.Fatalf("marker reopened after shutdown: %+v", m)
	}
	if exit := beginExitMarker(log, dir, "s3", true, false); !exit.Known || !exit.Clean || !exit.RestartRequested || exit.SessionID != "s2" {
		t.Fatalf("boot after a requested restart: %+v", exit)
	}

	// A non-owner never reads or writes the marker.
	activeExitMarker.Store(nil)
	before := read()
	if exit := beginExitMarker(log, dir, "s4", false, false); exit.Known {
		t.Fatalf("non-owner: %+v", exit)
	}
	recordExitClean("shutdown", false)
	if after := read(); after != before {
		t.Fatalf("non-owner changed the marker: %+v -> %+v", before, after)
	}
}
