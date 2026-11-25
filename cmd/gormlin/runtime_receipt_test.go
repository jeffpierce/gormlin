package main

// The 0.1.645 boot (gormlin:194) logged process_cpu_s_since_start=-4842203119 and interval_go_cpu_s 212.6 above
// interval_process_cpu_s 172.0. The process figure must be the process's processor time; the Go figure is named
// for what the runtime measures (busy slots, waiting in system calls included), not processor time.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

func TestProcessCPUSecondsIsTheProcessProcessorTime(t *testing.T) {
	first, ok := processCPUSeconds()
	if !ok {
		t.Skip("process times are not readable here")
	}
	deadline := time.Now().Add(50 * time.Millisecond)
	for x := 0; time.Now().Before(deadline); x++ {
		_ = x * x
	}
	second, _ := processCPUSeconds()
	if first < 0 || second < first || second > 1e6 { // a test process has used seconds, not 1e6 s or -4.8e9 s
		t.Fatalf("process cpu = %v then %v s, want 0 <= first <= second, both small", first, second)
	}
	if second-first < 0.01 {
		t.Fatalf("50 ms of spinning added %v s of process cpu", second-first)
	}
}

func TestRuntimeReceiptNamesGoBusyTime(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	writeRuntimeReceipt(log, "test-first")
	writeRuntimeReceipt(log, "test-second")
	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	var last map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &last); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"go_cpu_s_since_start", "interval_go_cpu_s", "interval_gc_share_of_go_cpu"} {
		if _, ok := last[gone]; ok {
			t.Fatalf("receipt still has %s: %v", gone, last)
		}
	}
	for _, key := range []string{"go_busy_s_since_start", "interval_go_busy_s", "interval_gc_share_of_go_busy"} {
		if _, ok := last[key]; !ok {
			t.Fatalf("receipt lacks %s: %v", key, last)
		}
	}
	if cpu, ok := last["process_cpu_s_since_start"].(float64); ok && cpu < 0 {
		t.Fatalf("process_cpu_s_since_start = %v", cpu)
	}
}
