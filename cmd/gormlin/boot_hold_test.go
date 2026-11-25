package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
)

// The first delivery of the configured level writes what homes.Open logged under the WARN launch floor (the
// 0.1.645 boot lost its jobs layout migration receipt that way, gormlin:194) and says so in one receipt.
func TestConfiguredLevelReleasesTheBootHold(t *testing.T) {
	var buf bytes.Buffer
	handler := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: diag.LevelTrace}))
	handler.HoldBelowFloor(diag.DefaultBootHoldLimit)
	log := slog.New(handler).With("session_id", "boot")
	log.Info("jobs layout migration finished", "module", "jobs", "receipt", true)
	if strings.Contains(buf.String(), "jobs layout migration finished") {
		t.Fatal("an INFO record passed the WARN launch floor before the configured level was read")
	}
	last := &lastApplied{}
	snapshot := config.Snapshot{Revision: 1, Config: config.Config{LoggingLevel: "info"}}
	if err := applyLoggingLevel(log, handler, snapshot, last); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`"msg":"jobs layout migration finished"`, `"held_until_level_known":true`,
		`"msg":"boot log hold released"`, `"held":1`, `"written":1`, `"session_id":"boot"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log lacks %s:\n%s", want, out)
		}
	}
	buf.Reset()
	snapshot.Revision = 2
	if err := applyLoggingLevel(log, handler, snapshot, last); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "boot log hold released") {
		t.Fatalf("a later revision released the hold again:\n%s", buf.String())
	}
}
