package main

import (
	"log/slog"
	"runtime/metrics"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The RAM pilot (host-3410) needs the host's own heap cost sampled often
// enough to see it grow between the ordinary three-minute runtime receipts.
// ramSamples writes one ram.sample line every quarter second for the length of
// a pilot launch and then stops. It never forces a collection: the numbers must
// be the runtime's own, and a forced GC would change the thing being measured.
// The sample slice is allocated once and reused, and the ticker is stopped on
// the way out, so the sampler leaves neither garbage nor a timer behind.
const (
	ramSampleInterval = 250 * time.Millisecond
	ramSampleWindow   = 410 * time.Second
)

// ramSampleNames is read in this order; ramSamples indexes it by position.
var ramSampleNames = []string{
	"/gc/heap/live:bytes",                 // live: marked reachable heap
	"/memory/classes/heap/objects:bytes",  // heap: bytes held in heap objects
	"/memory/classes/heap/unused:bytes",   // unused: spans without live objects
	"/memory/classes/heap/free:bytes",     // free: free heap memory not yet released to the OS
	"/memory/classes/heap/released:bytes", // released: returned to the OS
	"/memory/classes/total:bytes",         // total: every mapped runtime byte
	"/gc/heap/allocs:bytes",               // allocs: cumulative bytes allocated
	"/gc/cycles/total:gc-cycles",          // cycles: completed GC cycles
	"/cpu/classes/gc/total:cpu-seconds",   // gc_cpu: cumulative GC processor seconds
}

// ramSamples samples in-process for at most ramSampleWindow and returns.
func ramSamples(log *slog.Logger) {
	if log == nil {
		return
	}
	samples := make([]metrics.Sample, len(ramSampleNames))
	for i, name := range ramSampleNames {
		samples[i].Name = name
	}
	ticker := time.NewTicker(ramSampleInterval)
	defer ticker.Stop()
	deadline := time.Now().Add(ramSampleWindow)
	for {
		metrics.Read(samples)
		gcCPU := 0.0
		if samples[8].Value.Kind() == metrics.KindFloat64 {
			gcCPU = samples[8].Value.Float64()
		}
		log.Info("ram.sample", seam.LogKeyModule, string(seam.ModuleCLI),
			"live", samples[0].Value.Uint64(),
			"heap", samples[1].Value.Uint64(),
			"unused", samples[2].Value.Uint64(),
			"free", samples[3].Value.Uint64(),
			"released", samples[4].Value.Uint64(),
			"total", samples[5].Value.Uint64(),
			"allocs", samples[6].Value.Uint64(),
			"cycles", samples[7].Value.Uint64(),
			"gc_cpu", gcCPU)
		if !time.Now().Before(deadline) {
			return
		}
		<-ticker.C
	}
}
