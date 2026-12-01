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
	reporter.failedAt(log, "transient", "transcript_read_failed", "scan", "temporary", start)
	reporter.recovered(log, "transient")

	for i := 0; i < 3; i++ {
		cause := "transcript_read_failed"
		if i == 2 {
			cause = "read_deadline"
		}
		reporter.failedAt(log, "persistent", cause, "coordinate", "context deadline exceeded", start.Add(time.Duration(i)*time.Second))
	}
	reporter.failedAt(log, "persistent", "read_deadline", "scan", "context deadline exceeded", start.Add(4*time.Second))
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
	if warning["cause"] != "read_deadline" || warning["phase"] != "coordinate" {
		t.Fatalf("deadline warning lacks its phase: %v", warning)
	}

	var timed transcriptReadReporter
	timed.failedAt(log, "timed", "read_failed", "scan", "first", start)
	timed.failedAt(log, "timed", "read_failed", "coordinate", "persisted for 30s", start.Add(transcriptReadWarnAfter))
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
