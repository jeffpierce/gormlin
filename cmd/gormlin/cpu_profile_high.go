package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"time"
)

// highCPUProfileDuration is how long an automatic capture records once the host has been busy for a whole runtime
// receipt interval. highCPUProfileEvery is the least time between two captures, so a host that stays busy writes
// one profile per half hour, not one per receipt.
var (
	highCPUProfileDuration = 60 * time.Second
	highCPUProfileEvery    = 30 * time.Minute
)

// highCPUProfile is the one automatic capture that may be running.
var highCPUProfile struct {
	mu      sync.Mutex
	running bool
	last    time.Time
}

// maybeCaptureHighCPU starts a CPU profile when the last runtime receipt interval used at least thresholdCores of
// processor time on average (process_cpu_s, every thread of the host) - the busy-while-idle host that could only be
// profiled before by restarting it with --cpu-profile-after-seconds, which throws away the state that was busy.
// The capture runs for highCPUProfileDuration and lands at <logs>/cpu-high-<unix>.pprof; every capture is kept, as
// heap-high-<unix>.pprof captures are; its receipts name the path, the measured cores and the threshold. Only Go threads are
// sampled, and on Windows a Go thread waiting in a system call counts as running (cpu_profile.go): a profile that
// shows little Go work while process_cpu_s is high points at the browser engine's own threads.
func maybeCaptureHighCPU(log *slog.Logger, logsDir string, reading runtimeReading, thresholdCores float64) {
	if log == nil || thresholdCores <= 0 || !reading.procOK || reading.intervalS <= 0 {
		return
	}
	cores := reading.intervalProcCPU / reading.intervalS
	if cores < thresholdCores {
		return
	}
	highCPUProfile.mu.Lock()
	if highCPUProfile.running || (!highCPUProfile.last.IsZero() && time.Since(highCPUProfile.last) < highCPUProfileEvery) {
		highCPUProfile.mu.Unlock()
		return
	}
	highCPUProfile.running = true
	highCPUProfile.last = time.Now()
	highCPUProfile.mu.Unlock()

	path := filepath.Join(logsDir, fmt.Sprintf("cpu-high-%d.pprof", time.Now().Unix()))
	attrs := []any{"module", "cli", "receipt", true, "path", path, "interval_process_cores", cores,
		"interval_process_cpu_s", reading.intervalProcCPU, "interval_s", reading.intervalS,
		"threshold_cores", thresholdCores, "seconds", highCPUProfileDuration.Seconds(), "pid", os.Getpid()}
	file, err := os.CreateTemp(logsDir, ".cpu-high-*")
	if err == nil {
		err = pprof.StartCPUProfile(file)
		if err != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}
	if err != nil {
		highCPUProfile.mu.Lock()
		highCPUProfile.running = false
		highCPUProfile.mu.Unlock()
		// The one expected refusal is a profile already running (a boot-armed --cpu-profile-after-seconds capture):
		// that capture is covering this very stretch, so this is a receipt, not a failure.
		if file != nil && err.Error() == pprofCPUInUse {
			log.Info("high cpu profile skipped", append(attrs, "effect", "cpu_profile_not_started", "cause", "another_cpu_profile_running", "error", err.Error())...)
			return
		}
		log.Error("high cpu profile failed", append(attrs, "effect", "cpu_profile_not_written", "error_type", fmt.Sprintf("%T", err), "error", err.Error())...)
		return
	}
	log.Info("high cpu profile started", append(attrs, "effect", "cpu_profile_recording")...)
	time.AfterFunc(highCPUProfileDuration, func() {
		pprof.StopCPUProfile()
		err := file.Close()
		if err == nil {
			err = os.Rename(file.Name(), path)
		}
		highCPUProfile.mu.Lock()
		highCPUProfile.running = false
		highCPUProfile.mu.Unlock()
		if err != nil {
			_ = os.Remove(file.Name())
			log.Error("high cpu profile failed", append(attrs, "effect", "cpu_profile_not_written", "error_type", fmt.Sprintf("%T", err), "error", err.Error())...)
			return
		}
		log.Info("high cpu profile captured", append(attrs, "effect", "cpu_profile_written")...)
	})
}

// pprofCPUInUse is runtime/pprof's refusal when a CPU profile is already running. StartCPUProfile returns it as a
// plain fmt.Errorf with no sentinel, so it is recognised by its text; any other error is a real failure.
const pprofCPUInUse = "cpu profiling already in use"
