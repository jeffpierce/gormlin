package main

import (
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// afterReadyBackstop starts the previous-session diagnostics even if the
// window never reaches host-ready (a stuck composition), so crash evidence is
// never lost, only late.
const afterReadyBackstop = 30 * time.Second

// previousDiagnostics is the one background read of the old log tail. Nothing
// on the boot path reads that log: the goal sweep is answered by the exit
// marker. After the window is up this reads the tail once and feeds the
// Diagnostics ring seed, the previous-session evidence and crash WARN lines,
// and the OS crash report scan (a goroutine of its own).
type previousDiagnostics struct {
	log           *slog.Logger
	ring          *diag.Ring
	fileSink      *diag.FileSinkSlot
	bootStarted   time.Time
	instance      *singleinstance.Holder
	sessionID     string
	owner         bool
	crashReported bool
	started       atomic.Bool
}

// start runs the job at most once, in its own goroutine, and names what
// triggered it. It never blocks the caller.
func (p *previousDiagnostics) start(trigger string) {
	if p == nil || !p.started.CompareAndSwap(false, true) {
		return
	}
	go p.run(trigger)
}

func (p *previousDiagnostics) run(trigger string) {
	began := time.Now()
	_, _, format, path, _ := p.fileSink.State()
	cutoff := previousSessionCutoff(p.bootStarted, p.instance)
	p.log.Info("previous session diagnostics starting", "module", "cli", "receipt", true, "trigger", trigger,
		"path", path, "elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	data, err := diag.ReadPreviousTail(path, diag.PreviousLogReadLimit)
	if err != nil {
		p.log.Error("previous session evidence unreadable", "effect", "previous_session_crash_cannot_be_reported", "module", "cli", "receipt", true,
			"path", path, "cause", err.Error())
		p.log.Warn("previous diagnostics could not be read", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", "previous_log_unreadable")
		return
	}
	readMS := time.Since(began).Milliseconds()
	if err := p.ring.SeedPreviousBytes(data, format, cutoff.at); err != nil {
		p.log.Warn("previous diagnostics could not be read from active log sink", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", err.Error())
	}
	reportPreviousSession(p.log, path, cutoff, p.owner, p.crashReported, diag.ScanPreviousSessionBytes(data, cutoff.at, p.sessionID))
	p.log.Info("previous session diagnostics complete", "module", "cli", "receipt", true, "trigger", trigger,
		"tail_bytes", len(data), "read_ms", readMS, "elapsed_ms", time.Since(began).Milliseconds(),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
}
