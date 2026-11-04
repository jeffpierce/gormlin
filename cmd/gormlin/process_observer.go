package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// installProcessObserver routes procspawn's spawn/exit events to the
// "process" module: a failed spawn always warns; spawns and exits are Debug.
// Events carry the executable's base name and argument count only.
func installProcessObserver(log *slog.Logger) {
	module := string(seam.ModuleProcess)
	procspawn.SetObserver(func(e procspawn.Event) {
		attrs := []any{"module", module, "phase", e.Phase, "method", e.Method,
			"executable", e.Executable, "argc", e.Argc}
		switch e.Phase {
		case "spawn_failed":
			log.Warn("process spawn failed", append(attrs, "effect", "command_not_started", "setpgid", e.Setpgid, "cause", e.Err)...)
		case "spawned":
			log.Debug("process spawned", append(attrs, "pid", e.Pid, "setpgid", e.Setpgid)...)
		default:
			log.Debug("process exited", append(attrs, "pid", e.Pid, "exit_code", e.ExitCode,
				"signaled", e.Signaled, "elapsed_ms", e.Elapsed.Milliseconds())...)
		}
	})
}
