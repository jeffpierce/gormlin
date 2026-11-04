package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// goroutineDumpFilePrefix names the stack dump written under <launch
// root>/logs; the suffix is the Unix time the dump was taken so repeated
// arming never overwrites an earlier capture.
const goroutineDumpFilePrefix = "goroutines-"

// armGoroutineDump schedules one dump of every goroutine's stack N seconds
// after boot (diagnostics only, --dump-goroutines-after-seconds). Windows has
// no SIGQUIT, so a process that stops making progress — the wave-4 shutdown
// hang, where every receipt through shutdown-diag landed and the exit never
// happened — has no built-in way to say where it is blocked. This is that
// way: the dump lands on the launch root next to the JSON log, and a
// receipt names the path and byte count so the operator can find it without
// reading code. A negative or zero N arms nothing.
func armGoroutineDump(log *slog.Logger, logsDir string, afterSeconds int) {
	if afterSeconds <= 0 {
		return
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "goroutine-dump-armed",
		"after_seconds", afterSeconds, "dir", logsDir)
	time.AfterFunc(time.Duration(afterSeconds)*time.Second, func() {
		path := filepath.Join(logsDir, fmt.Sprintf("%s%d.txt", goroutineDumpFilePrefix, time.Now().Unix()))
		buf := captureAllStacks()
		err := os.WriteFile(path, buf, 0o600)
		if err != nil {
			log.Error("goroutine dump failed", "effect", "goroutine_dump_not_written", "module", "cli", "receipt", true, "stage", "goroutine-dump",
				"error_type", fmt.Sprintf("%T", err), "error", err.Error(), "path", path)
			return
		}
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "goroutine-dump",
			"path", path, "bytes", len(buf), "goroutines", runtime.NumGoroutine())
	})
}

// captureAllStacks grows the buffer until runtime.Stack fits every goroutine.
func captureAllStacks() []byte {
	size := 1 << 16
	for {
		buf := make([]byte, size)
		n := runtime.Stack(buf, true)
		if n < size {
			return buf[:n]
		}
		size *= 2
	}
}
