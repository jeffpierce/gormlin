package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The settings files watch reads nothing and wakes no follower while neither
// file changes, keeps its last check current (the secure policy's freshness),
// and reports a change of either file within a check.
func TestSettingsFilesWatchReportsOnlyAChangedFile(t *testing.T) {
	dir := t.TempDir()
	override, settings := filepath.Join(dir, "gormlin.json"), filepath.Join(dir, "settings.json")
	for _, path := range []string{override, settings} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var followed atomic.Int32
	stop := followSettingsFiles(func() { followed.Add(1) })
	t.Cleanup(stop)
	ctx, cancel := context.WithCancel(context.Background())
	changed, done := startSettingsFilesWatch(ctx, override, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { cancel(); <-done })

	time.Sleep(2*settingsFilesCheckInterval + 300*time.Millisecond)
	if n := followed.Load(); n != 0 {
		t.Fatalf("followers ran %d times with neither file changed", n)
	}
	select {
	case <-changed.C():
		t.Fatal("gormlin.json was reported changed while it stood still")
	default:
	}
	if age := time.Since(settingsFilesCheckedAt()); age > settingsFilesCheckInterval+200*time.Millisecond {
		t.Fatalf("the last check is %s old", age)
	}

	if err := os.WriteFile(settings, []byte(`{"secure_browsing":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*settingsFilesCheckInterval, func() bool { return followed.Load() == 1 }, "a settings.json edit did not reach the followers")
	select {
	case <-changed.C():
		t.Fatal("a settings.json edit was reported as a gormlin.json change")
	default:
	}
	if err := os.WriteFile(override, []byte(`{"general":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed.C():
	case <-time.After(2 * settingsFilesCheckInterval):
		t.Fatal("a gormlin.json edit was not reported")
	}
	waitUntil(t, time.Second, func() bool { return followed.Load() == 2 }, "a gormlin.json edit did not reach the followers")
}

func waitUntil(t *testing.T, within time.Duration, done func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(within); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s within %s", what, within)
		}
	}
}
