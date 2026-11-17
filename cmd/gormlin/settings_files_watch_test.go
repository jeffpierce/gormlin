package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// settingsWatchLog counts the watch's comparisons and remembers its mode.
type settingsWatchLog struct {
	compared atomic.Int64
	mode     atomic.Value
}

func (l *settingsWatchLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *settingsWatchLog) Handle(_ context.Context, r slog.Record) error {
	switch r.Message {
	case "settings files compared":
		l.compared.Add(1)
	case "settings files watch started":
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "mode" {
				l.mode.Store(a.Value.String())
			}
			return true
		})
	}
	return nil
}
func (l *settingsWatchLog) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *settingsWatchLog) WithGroup(string) slog.Handler      { return l }

// The settings files watch compares nothing and wakes no follower while
// neither file changes, keeps the secure policy's freshness current, and
// reports an edit of either file as soon as the folder's change notification
// does, gormlin.json's edit also to its own signal.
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
	logs := &settingsWatchLog{}
	ctx, cancel := context.WithCancel(context.Background())
	changed, done := startSettingsFilesWatch(ctx, override, slog.New(logs))
	t.Cleanup(func() { cancel(); <-done })
	if mode, _ := logs.mode.Load().(string); mode != "change_notification" {
		t.Fatalf("watch mode = %q, want change_notification", mode)
	}

	time.Sleep(100 * time.Millisecond)
	atStart := logs.compared.Load()
	time.Sleep(400 * time.Millisecond)
	if n := logs.compared.Load(); n != atStart {
		t.Fatalf("the watch compared the files %d times while neither changed", n-atStart)
	}
	if n := followed.Load(); n != 0 {
		t.Fatalf("followers ran %d times with neither file changed", n)
	}
	select {
	case <-changed.C():
		t.Fatal("gormlin.json was reported changed while it stood still")
	default:
	}
	if age := time.Since(settingsFilesCheckedAt()); age > 100*time.Millisecond {
		t.Fatalf("the files were last known current %s ago while the notification watches them", age)
	}

	edited := time.Now()
	if err := os.WriteFile(settings, []byte(`{"secure_browsing":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool { return followed.Load() == 1 }, "a settings.json edit did not reach the followers")
	if took := time.Since(edited); took > 300*time.Millisecond {
		t.Fatalf("a settings.json edit reached the followers after %s", took)
	}
	select {
	case <-changed.C():
		t.Fatal("a settings.json edit was reported as a gormlin.json change")
	default:
	}
	edited = time.Now()
	if err := os.WriteFile(override, []byte(`{"general":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed.C():
	case <-time.After(time.Second):
		t.Fatal("a gormlin.json edit was not reported")
	}
	t.Logf("gormlin.json edit reported after %s", time.Since(edited))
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
