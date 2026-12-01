package heartbeatruntime

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestTranscriptReadIssueLevelsOnlyAfterPersistence(t *testing.T) {
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var reporter transcriptReadReporter
	start := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)

	// A failure that clears before the threshold is DEBUG-only; recovery is silent.
	reporter.failedAt(log, "transient", "transcript_read_failed", "temporary", 0, start)
	reporter.recovered(log, "transient")

	for i := 0; i < 3; i++ {
		wait := int64(0)
		cause := "transcript_read_failed"
		if i == 2 {
			cause, wait = "lock_wait_deadline", 3051
		}
		reporter.failedAt(log, "persistent", cause, "context deadline exceeded", wait, start.Add(time.Duration(i)*time.Second))
	}
	reporter.failedAt(log, "persistent", "lock_wait_deadline", "context deadline exceeded", 3200, start.Add(4*time.Second))
	reporter.recovered(log, "persistent")
	reporter.recovered(log, "persistent")

	var levels []string
	var warning map[string]any
	var recovery map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["msg"] == "heartbeat.transcript_read_failed" {
			levels = append(levels, record["level"].(string))
			if record["level"] == "WARN" {
				warning = record
			}
		}
		if record["msg"] == "heartbeat.transcript_read_recovered" {
			recovery = record
		}
	}
	want := []string{"DEBUG", "DEBUG", "DEBUG", "WARN", "DEBUG"}
	if strings.Join(levels, ",") != strings.Join(want, ",") || recovery == nil || recovery["level"] != "INFO" || recovery["occurrence_id"] != "persistent" {
		t.Fatalf("levels=%v recovery=%v; want %v and one INFO recovery for persistent", levels, recovery, want)
	}
	if warning["cause"] != "lock_wait_deadline" || warning["wait_ms"] != float64(3051) {
		t.Fatalf("lock wait warning lacks classification and measured wait: %v", warning)
	}

	var timed transcriptReadReporter
	timed.failedAt(log, "timed", "read_failed", "first", 0, start)
	timed.failedAt(log, "timed", "read_failed", "persisted for 30s", 0, start.Add(transcriptReadWarnAfter))
	var timedWarning bool
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["msg"] == "heartbeat.transcript_read_failed" && record["occurrence_id"] == "timed" && record["level"] == "WARN" {
			timedWarning = true
		}
	}
	if !timedWarning {
		t.Fatal("30-second persistence did not raise the failure to WARN")
	}
}
