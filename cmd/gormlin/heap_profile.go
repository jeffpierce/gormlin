package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"time"
)

// heapProfileFilePrefix names the heap profiles written under <launch root>/logs;
// the file is heap-<seconds after boot>s-<unix>.pprof.
const heapProfileFilePrefix = "heap-"

// parseHeapProfileSeconds reads --heap-profile-at-seconds: a comma-separated
// list of whole seconds after boot, each >= 0. Empty means none.
func parseHeapProfileSeconds(raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []int
	for _, part := range strings.Split(raw, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("--heap-profile-at-seconds wants whole seconds >= 0 separated by commas, got %q", part)
		}
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// armHeapProfiles writes a heap profile at each given second after boot
// (diagnostics only). A large host cannot say from its log what holds its
// memory; the profile names the allocating call path of every live byte.
// Each capture runs a collection first, so inuse_space is what is still
// reachable, and its receipt carries the heap before and after that
// collection. `go tool pprof -sample_index=inuse_space -top <exe> <file>`
// reads it; alloc_space shows everything allocated since start.
func armHeapProfiles(log *slog.Logger, logsDir string, atSeconds []int) {
	if len(atSeconds) == 0 {
		return
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "heap-profile-armed",
		"at_seconds", fmt.Sprint(atSeconds), "dir", logsDir)
	since := bootClock.sinceProcessStart()
	for _, at := range atSeconds {
		at := at
		delay := time.Duration(at)*time.Second - since
		if delay < 0 {
			delay = 0
		}
		time.AfterFunc(delay, func() { writeHeapProfile(log, logsDir, at) })
	}
}

func writeHeapProfile(log *slog.Logger, logsDir string, at int) {
	started := time.Now()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	runtime.GC()
	runtime.ReadMemStats(&after)
	path := filepath.Join(logsDir, fmt.Sprintf("%s%ds-%d.pprof", heapProfileFilePrefix, at, time.Now().Unix()))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err == nil {
		err = pprof.Lookup("heap").WriteTo(file, 0)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Error("heap profile failed", "effect", "heap_profile_not_written", "module", "cli", "receipt", true, "stage", "heap-profile",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error(), "path", path)
		return
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "heap-profile", "path", path, "at_seconds", at,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(),
		"heap_alloc_before_gc_bytes", before.HeapAlloc, "heap_alloc_after_gc_bytes", after.HeapAlloc,
		"heap_inuse_after_gc_bytes", after.HeapInuse, "heap_sys_bytes", after.HeapSys, "heap_objects_after_gc", after.HeapObjects,
		"took_ms", time.Since(started).Milliseconds())
}
