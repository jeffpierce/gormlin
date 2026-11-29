package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lockedBuffer is boot_parallel_test.go's.

// Jeff, 2026-11-29 14:46 PT: the host was busy while idle and could not be profiled without a restart that throws
// away the busy state. A runtime receipt interval at or over the threshold starts one CPU profile that is kept
// under its own name; a second busy interval inside 30 minutes does not start another; a quiet interval starts none.
func TestBusyIntervalCapturesOneCPUProfileAndKeepsIt(t *testing.T) {
	oldDuration, oldEvery := highCPUProfileDuration, highCPUProfileEvery
	highCPUProfileDuration, highCPUProfileEvery = 200*time.Millisecond, 30*time.Minute
	highCPUProfile.mu.Lock()
	highCPUProfile.running, highCPUProfile.last = false, time.Time{}
	highCPUProfile.mu.Unlock()
	defer func() { highCPUProfileDuration, highCPUProfileEvery = oldDuration, oldEvery }()

	dir := t.TempDir()
	var out lockedBuffer
	log := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelInfo}))

	quiet := runtimeReading{intervalS: 180, intervalProcCPU: 30, procOK: true} // 0.17 cores
	maybeCaptureHighCPU(log, dir, quiet, 0.5)
	if strings.Contains(out.String(), "high cpu profile") {
		t.Fatalf("a quiet interval started a capture: %s", out.String())
	}

	busy := runtimeReading{intervalS: 180, intervalProcCPU: 270, procOK: true} // 1.5 cores
	maybeCaptureHighCPU(log, dir, busy, 0.5)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "high cpu profile captured") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	text := out.String()
	if !strings.Contains(text, "high cpu profile started") || !strings.Contains(text, "high cpu profile captured") {
		t.Fatalf("a busy interval did not record a profile: %s", text)
	}
	if !strings.Contains(text, `"interval_process_cores":1.5`) || !strings.Contains(text, `"threshold_cores":0.5`) {
		t.Fatalf("the receipt does not say how busy the host was against what threshold: %s", text)
	}
	profiles, _ := filepath.Glob(filepath.Join(dir, "cpu-high-*.pprof"))
	if len(profiles) != 1 {
		t.Fatalf("want one kept profile named cpu-high-<unix>.pprof, found %v", profiles)
	}
	if stat, err := os.Stat(profiles[0]); err != nil || stat.Size() == 0 {
		t.Fatalf("profile %s missing or empty: %v", profiles[0], err)
	}
	if temps, _ := filepath.Glob(filepath.Join(dir, ".cpu-high-*")); len(temps) != 0 {
		t.Fatalf("temp files left: %v", temps)
	}

	before := strings.Count(out.String(), "high cpu profile started")
	maybeCaptureHighCPU(log, dir, busy, 0.5)
	if strings.Count(out.String(), "high cpu profile started") != before {
		t.Fatal("a second busy interval inside 30 minutes started another capture")
	}
}
