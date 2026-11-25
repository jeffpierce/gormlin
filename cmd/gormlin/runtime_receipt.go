package main

import (
	"log/slog"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

// The runtime receipt says what the host process itself is costing: Go heap,
// garbage collection, goroutines, processor time the whole process used
// (process_cpu_s: kernel plus user time of every thread, Go and CEF), and how
// long Go's GOMAXPROCS slots were busy (go_busy_s). go_busy_s is not processor
// time: it is the Go runtime's /cpu/classes total minus idle, which counts a
// slot as busy while its goroutine waits in a system call or native call
// (a file open, a pipe read), so it can exceed process_cpu_s; the runtime
// itself says to compare it only with its own classes, as the GC share does.
// A host that is busy or large while nothing happens could not say so from
// its log before this. At the boot milestones it is a "boot receipt" (stage runtime),
// which every log level keeps like the other boot receipts; after that it is
// a "runtime receipt" every runtimeReceiptInterval, at INFO, and at WARN when
// heap or collector cost crosses the thresholds below.
const (
	runtimeReceiptInterval = 3 * time.Minute
	// runtimeWarnHeapInuse is far above a healthy host's working heap (a few
	// hundred MB); crossing it means something is holding data it should not.
	runtimeWarnHeapInuse = 2 << 30
	// runtimeWarnGCShare is the collector's share of Go's busy time since the
	// previous receipt; above it, allocation churn is the cost.
	runtimeWarnGCShare = 0.25
	// runtimeGCShareMinCPU is the Go busy time an interval needs before its
	// collector share is judged; over a few milliseconds the share is noise.
	runtimeGCShareMinCPU = 1.0
)

// runtimeMilestones are the boot stages that also write a runtime receipt.
var runtimeMilestones = map[string]bool{"homes-open": true, "stores-ready": true, "window-handoff": true}

const runtimeTriggerPeriodic = "periodic"

var runtimeMetricNames = []string{
	"/cpu/classes/total:cpu-seconds",
	"/cpu/classes/idle:cpu-seconds",
	"/cpu/classes/gc/total:cpu-seconds",
	"/gc/heap/live:bytes",
}

type runtimeSample struct {
	at                     time.Time
	goBusy, gcCPU, procCPU float64 // cumulative seconds
}

var runtimeReceipts struct {
	once sync.Once
	mu   sync.Mutex
	last runtimeSample
}

// armRuntimeReceipts starts the periodic receipt once per process.
func armRuntimeReceipts(log *slog.Logger) {
	runtimeReceipts.once.Do(func() {
		writeRuntimeReceipt(log, "armed")
		go func() {
			ticker := time.NewTicker(runtimeReceiptInterval)
			defer ticker.Stop()
			for range ticker.C {
				writeRuntimeReceipt(log, runtimeTriggerPeriodic)
			}
		}()
	})
}

// writeRuntimeReceipt reads the runtime once and logs it; trigger names why
// (armed, periodic, or the boot stage that just finished).
func writeRuntimeReceipt(log *slog.Logger, trigger string) {
	if log == nil {
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	samples := make([]metrics.Sample, len(runtimeMetricNames))
	for i, name := range runtimeMetricNames {
		samples[i].Name = name
	}
	metrics.Read(samples)
	value := func(i int) float64 {
		switch samples[i].Value.Kind() {
		case metrics.KindFloat64:
			return samples[i].Value.Float64()
		case metrics.KindUint64:
			return float64(samples[i].Value.Uint64())
		}
		return 0
	}
	procCPU, procOK := processCPUSeconds()
	now := runtimeSample{at: time.Now(), goBusy: value(0) - value(1), gcCPU: value(2), procCPU: procCPU}

	runtimeReceipts.mu.Lock()
	prev := runtimeReceipts.last
	runtimeReceipts.last = now
	runtimeReceipts.mu.Unlock()

	message := "runtime receipt"
	attrs := []any{"module", "cli", "receipt", true, "trigger", trigger,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(),
		"heap_alloc_bytes", mem.HeapAlloc, "heap_inuse_bytes", mem.HeapInuse, "heap_sys_bytes", mem.HeapSys,
		"heap_live_bytes", uint64(value(3)), "heap_objects", mem.HeapObjects, "sys_bytes", mem.Sys,
		"gc_count", mem.NumGC, "gc_cpu_fraction_since_start", mem.GCCPUFraction,
		"gc_pause_total_ms", mem.PauseTotalNs / uint64(time.Millisecond),
		"goroutines", runtime.NumGoroutine(), "gomaxprocs", runtime.GOMAXPROCS(0),
		"go_busy_s_since_start", now.goBusy}
	if procOK {
		attrs = append(attrs, "process_cpu_s_since_start", now.procCPU)
	}
	// The parsed transcripts held in memory, the largest heap holder before
	// they were bounded (gormlin_bugs:275). Bytes are transcript file bytes.
	if cache, ok := conversation.ReadTranscriptCacheStats(); ok {
		attrs = append(attrs, "transcript_cache_conversations", cache.Conversations, "transcript_cache_bytes", cache.Bytes,
			"transcript_cache_budget_bytes", cache.BudgetBytes, "transcript_cache_evictions", cache.Evictions,
			"transcript_cache_evicted_bytes", cache.EvictedBytes)
	}
	if trigger != runtimeTriggerPeriodic {
		message = "boot receipt" // kept at every level (diag.CrashEvidence), like the other boot stages
		attrs = append(attrs, "stage", "runtime")
	}
	gcShare := 0.0
	if !prev.at.IsZero() {
		wall := now.at.Sub(prev.at).Seconds()
		goUsed := now.goBusy - prev.goBusy
		if goUsed >= runtimeGCShareMinCPU {
			gcShare = (now.gcCPU - prev.gcCPU) / goUsed
		}
		attrs = append(attrs, "interval_s", wall, "interval_go_busy_s", goUsed, "interval_gc_share_of_go_busy", gcShare)
		if procOK {
			attrs = append(attrs, "interval_process_cpu_s", now.procCPU-prev.procCPU)
		}
	}
	switch {
	case mem.HeapInuse >= runtimeWarnHeapInuse:
		log.Warn(message, append(attrs, "effect", "host_memory_high", "cause", "heap_inuse_over_threshold",
			"threshold_bytes", uint64(runtimeWarnHeapInuse))...)
	case gcShare >= runtimeWarnGCShare:
		log.Warn(message, append(attrs, "effect", "host_cpu_spent_collecting_garbage", "cause", "gc_share_over_threshold",
			"threshold_share", runtimeWarnGCShare)...)
	default:
		log.Info(message, attrs...)
	}
}
