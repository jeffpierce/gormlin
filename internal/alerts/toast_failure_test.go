package alerts

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const sampleToastCLIXML = "#< CLIXML\r\n<Objs Version=\"1.1.0.1\" xmlns=\"http://schemas.microsoft.com/powershell/2004/04\"><S S=\"Error\">Exception calling &quot;CreateToastNotifier&quot; with &quot;1&quot; argument(s): &quot;The notification platform is unavailable.&quot;_x000D__x000A_At line:1 char:1</S></Objs>"

func TestToastOutageWarnsOnceAndClosesAfterRecovery(t *testing.T) {
	var logs bytes.Buffer
	d := NewToastDelivery(nil, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	event := seam.AlertEvent{ID: "hold:test", EventKind: seam.AlertTaskHolding}
	notice := ToastNotice{Event: event}
	start := time.Date(2026, 11, 30, 20, 33, 0, 0, time.UTC)

	// Nine failures over 34 seconds, followed by a successful native delivery.
	for attempt := 0; attempt < 9; attempt++ {
		d.noteToastFailure(event, notice, errors.New(sampleToastCLIXML), nativeToastCause(sampleToastCLIXML), start.Add(time.Duration(attempt)*4250*time.Millisecond))
	}
	d.noteToastSuccess(event, notice, start.Add(35*time.Second))

	records := toastLogRecords(t, logs.String())
	warns, closes, debug := 0, 0, 0
	for _, record := range records {
		switch record["level"] {
		case "WARN":
			warns++
			if record["cause"] != "The notification platform is unavailable." {
				t.Errorf("WARN cause = %v", record["cause"])
			}
			if record["attempt_count"] != float64(3) {
				t.Errorf("WARN attempt_count = %v, want 3", record["attempt_count"])
			}
		case "INFO":
			if record["msg"] == "alerts toast outage recovered" {
				closes++
				if record["receipt"] != true {
					t.Errorf("recovery receipt = %v, want true", record["receipt"])
				}
			}
		case "DEBUG":
			debug++
		}
	}
	if warns != 1 || closes != 1 || debug != 9 {
		t.Fatalf("WARN=%d recovery INFO=%d DEBUG failures=%d, want 1, 1, 9", warns, closes, debug)
	}
}

func TestToastOutageCauseChangeKeepsOneSinkOutage(t *testing.T) {
	var logs bytes.Buffer
	d := NewToastDelivery(nil, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	event := seam.AlertEvent{ID: "hold:cause-change", EventKind: seam.AlertTaskHolding}
	notice := ToastNotice{Event: event}
	start := time.Date(2026, 11, 30, 20, 33, 0, 0, time.UTC)

	for attempt := 0; attempt < 3; attempt++ {
		d.noteToastFailure(event, notice, errors.New("cause A"), "cause A", start.Add(time.Duration(attempt)*time.Second))
	}
	for attempt := 0; attempt < 4; attempt++ {
		d.noteToastFailure(event, notice, errors.New("cause B"), "cause B", start.Add(time.Duration(attempt+3)*time.Second))
	}
	d.noteToastSuccess(event, notice, start.Add(8*time.Second))

	assertToastLogCounts(t, logs.String(), 1, 1, 7)
	records := toastLogRecords(t, logs.String())
	last := records[len(records)-1]
	if last["cause"] != "cause B" || last["receipt"] != true {
		t.Fatalf("recovery INFO = %v, want cause B and receipt=true", last)
	}
}

func TestToastOutageAlternatingCausesStillWarns(t *testing.T) {
	var logs bytes.Buffer
	d := NewToastDelivery(nil, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	event := seam.AlertEvent{ID: "hold:alternating-causes", EventKind: seam.AlertTaskHolding}
	notice := ToastNotice{Event: event}
	start := time.Date(2026, 11, 30, 20, 33, 0, 0, time.UTC)
	for attempt := 0; attempt < 20; attempt++ {
		cause := "cause A"
		if attempt%2 == 1 {
			cause = "cause B"
		}
		d.noteToastFailure(event, notice, errors.New(cause), cause, start.Add(time.Duration(attempt)*time.Second))
	}
	d.noteToastSuccess(event, notice, start.Add(21*time.Second))

	assertToastLogCounts(t, logs.String(), 1, 1, 20)
	records := toastLogRecords(t, logs.String())
	last := records[len(records)-1]
	if last["cause"] != "cause B" || last["receipt"] != true {
		t.Fatalf("recovery INFO = %v, want cause B and receipt=true", last)
	}
}

func assertToastLogCounts(t *testing.T, text string, wantWarn, wantInfo, wantDebug int) {
	t.Helper()
	warn, info, debug := 0, 0, 0
	for _, record := range toastLogRecords(t, text) {
		if record["module"] != "alerts" {
			t.Errorf("record module = %v, want alerts: %v", record["module"], record)
		}
		switch record["level"] {
		case "WARN":
			warn++
		case "INFO":
			info++
		case "DEBUG":
			debug++
		}
	}
	t.Logf("observed WARN=%d INFO=%d DEBUG=%d", warn, info, debug)
	if warn != wantWarn || info != wantInfo || debug != wantDebug {
		t.Fatalf("WARN=%d INFO=%d DEBUG=%d, want %d %d %d", warn, info, debug, wantWarn, wantInfo, wantDebug)
	}
}

func TestToastTransientFailureDoesNotWarn(t *testing.T) {
	var logs bytes.Buffer
	d := NewToastDelivery(nil, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	event := seam.AlertEvent{ID: "hold:transient", EventKind: seam.AlertTaskHolding}
	d.noteToastFailure(event, ToastNotice{Event: event}, errors.New("temporary native failure"), "temporary native failure", time.Now())

	records := toastLogRecords(t, logs.String())
	for _, record := range records {
		if record["level"] == "WARN" {
			t.Fatalf("transient failure emitted WARN: %v", record)
		}
	}
	if len(records) != 1 || records[0]["level"] != "DEBUG" {
		t.Fatalf("records = %v, want one DEBUG failure", records)
	}
	if records[0]["error"] != "temporary native failure" {
		t.Errorf("DEBUG error = %v", records[0]["error"])
	}
}

func TestToastFailureWarnsAfterThirtySeconds(t *testing.T) {
	var logs bytes.Buffer
	d := NewToastDelivery(nil, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	event := seam.AlertEvent{ID: "hold:slow", EventKind: seam.AlertTaskHolding}
	notice := ToastNotice{Event: event}
	start := time.Now()
	err := errors.New("same native failure")
	d.noteToastFailure(event, notice, err, err.Error(), start)
	d.noteToastFailure(event, notice, err, err.Error(), start.Add(30*time.Second))

	records := toastLogRecords(t, logs.String())
	if len(records) != 3 || records[2]["level"] != "WARN" {
		t.Fatalf("records = %v, want two DEBUG failures then WARN", records)
	}
	if records[2]["duration_ms"] != float64(30000) {
		t.Errorf("WARN duration_ms = %v, want 30000", records[2]["duration_ms"])
	}
}

func TestPowerShellCLIXMLErrorCauseIsPlainText(t *testing.T) {
	got := nativeToastCause("powershell exited: " + sampleToastCLIXML)
	if got != "The notification platform is unavailable." {
		t.Fatalf("nativeToastCause() = %q", got)
	}
	if strings.Contains(got, "CLIXML") || strings.Contains(got, "_x000D_") {
		t.Fatalf("cause retained serialized PowerShell output: %q", got)
	}
}

func toastLogRecords(t *testing.T, text string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log record: %v: %s", err, line)
		}
		records = append(records, record)
	}
	return records
}
