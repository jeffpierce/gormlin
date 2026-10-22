package diag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The agent-scroll crash (SIGTRAP inside the native wheel) left no evidence:
// the only receipt followed the call and the file sink was asynchronous. These
// pin the three links that now carry that evidence across a process death.

func TestFlushBeforeWritesEarlierRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gormlin.log.jsonl")
	sink, err := NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot := NewFileSinkSlot(sink, "json", path)
	defer slot.Close()
	log := slog.New(New(slot.Handler())).With("session_id", "s1")
	log.Info(InputDispatchingMessage, "module", "browser", "receipt", true, "dispatch_id", "d1")
	if err := FlushBefore(context.Background(), log.Handler(), time.Second); err != nil {
		t.Fatalf("flush: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"dispatch_id":"d1"`) {
		t.Fatalf("flushed record not on disk: %q %v", data, err)
	}
	if err := FlushBefore(context.Background(), slog.NewTextHandler(os.Stderr, nil), time.Second); !errors.Is(err, ErrFlushUnsupported) {
		t.Fatalf("plain handler flush = %v, want ErrFlushUnsupported", err)
	}
}

func TestScanPreviousSessionFindsOpenDispatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gormlin.log.jsonl")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	base := slog.New(slog.NewJSONHandler(file, nil))
	older := base.With("session_id", "older")
	older.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks")
	older.Info(InputDispatchingMessage, "module", "browser", "dispatch_id", "a1", "action", "scroll")
	older.Info(InputDispatchedMessage, "module", "browser", "dispatch_id", "a1")
	older.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "shutdown-diag")
	crashed := base.With("session_id", "crashed")
	crashed.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks")
	crashed.Info("cef.dispatch.started", "module", "browser", "dispatch_id", 17)
	crashed.Info(InputDispatchingMessage, "module", "browser", "receipt", true, "dispatch_id", "b7",
		"action", "scroll", "handle", 3, "direction", "down", "typed_secret_token", "x",
		"preflight", slog.GroupValue(slog.String("container_hidden", "true"), slog.String("ever_shown", "true")))
	time.Sleep(5 * time.Millisecond) // Windows clock granularity: keep records strictly before the cutoff
	cutoff := time.Now()
	time.Sleep(5 * time.Millisecond)
	base.With("session_id", "current").Info("boot receipt", "module", "cli", "stage", "diag-sinks")
	file.Close()

	prev, found, err := ScanPreviousSession(path, 0, cutoff, "current")
	if err != nil || !found {
		t.Fatalf("scan: found=%v err=%v", found, err)
	}
	if prev.SessionID != "crashed" || prev.CleanExit || prev.EndedBy != "" || !prev.BootObserved || prev.OpenDispatches != 1 {
		t.Fatalf("summary = %+v", prev)
	}
	open := prev.LastOpenDispatch
	if open == nil || open.Attrs["dispatch_id"] != "b7" || open.Attrs["handle"] != "3" ||
		open.Attrs["preflight.container_hidden"] != "true" || open.Attrs["preflight.ever_shown"] != "true" {
		t.Fatalf("open dispatch = %+v", open)
	}
	if _, leaked := open.Attrs["typed_secret_token"]; leaked {
		t.Fatal("sensitive key copied into boot evidence")
	}
}

func TestParseIPSReadsOnlyExceptionAndTopFrames(t *testing.T) {
	report := `{"app_name":"gormlin","bug_type":"309","name":"gormlin"}
{"exception":{"type":"EXC_BREAKPOINT","signal":"SIGTRAP","codes":"0x1, 0x2","subtype":"secret"},
 "faultingThread":1,
 "threads":[{"id":1,"frames":[]},{"id":2,"triggered":true,"queue":"com.apple.main-thread","name":"CrBrowserMain",
   "threadState":{"x":[{"value":1}]},
   "frames":[{"imageOffset":4096,"imageIndex":0,"symbol":"ForwardMouseEventWithLatencyInfo"},{"imageOffset":255,"imageIndex":7}]}],
 "usedImages":[{"name":"Chromium Embedded Framework","path":"/Users/someone/Gormlin.app/x"}]}`
	parsed, err := ParseIPS([]byte(report), 1)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ExceptionType != "EXC_BREAKPOINT" || parsed.Signal != "SIGTRAP" || parsed.CrashedThread != 1 ||
		parsed.ThreadName != "CrBrowserMain" || parsed.ThreadQueue != "com.apple.main-thread" ||
		len(parsed.Frames) != 1 || parsed.Frames[0] != "Chromium Embedded Framework+0x1000" {
		t.Fatalf("parsed = %+v", parsed)
	}
}

// The diag-sinks boot receipt's pid and window_owner are read back by the next
// boot: a headless launch after a crashed window must not hide that window.
func TestScanPreviousSessionsKeepsNewestWindowSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gormlin.log.jsonl")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	base := slog.New(slog.NewJSONHandler(file, nil))
	window := base.With("session_id", "window")
	window.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks", "pid", 4242, "window_owner", true)
	window.Info("turn running", "module", "message")
	headless := base.With("session_id", "headless")
	headless.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks", "pid", 77, "window_owner", false)
	legacy := base.With("session_id", "legacy")
	legacy.Info("window receipt", "module", "cli", "receipt", true, "stage", "shell-start")
	headless.Info("dump written", "module", "cli")
	file.Close()

	got, err := ScanPreviousSessions(path, 0, time.Time{}, "current")
	if err != nil || got.Newest == nil || got.Window == nil {
		t.Fatalf("scan = %+v err=%v", got, err)
	}
	if got.Newest.SessionID != "headless" || got.Newest.Window || got.Newest.MainPID != 77 {
		t.Fatalf("newest = %+v", got.Newest)
	}
	if got.Window.SessionID != "legacy" {
		t.Fatalf("newest window = %+v, want the legacy shell-start session", got.Window)
	}
	before, err := ScanPreviousSessions(path, 0, time.Time{}, "legacy")
	if err != nil || before.Window == nil || before.Window.SessionID != "window" || before.Window.MainPID != 4242 || before.Window.CleanExit {
		t.Fatalf("window session = %+v err=%v", before.Window, err)
	}
}
