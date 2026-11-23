package diag

// handler_level_floor_test.go - the standard level ladder
// trace < debug < info < warn < error and how it combines with debugModules.
//
// Jeff (2026-11-22): INFO must show at INFO level regardless of the module list,
// and WARN is the default. Receipts get no exemption (parked, gormlin:155 #3): at
// the WARN default they do not print. Named debug modules reach DEBUG whatever the
// floor. These rows pin that shared contract.

import (
	"context"
	"log/slog"
	"testing"
)

func messagesOf(records []slog.Record) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.Message)
	}
	return out
}

func emitLadder(logger *slog.Logger, module string) {
	logger.Log(context.Background(), LevelTrace, "trace", AttrModule, module)
	logger.Debug("debug", AttrModule, module)
	logger.Info("info", AttrModule, module)
	logger.Warn("warn", AttrModule, module)
	logger.Error("error", AttrModule, module)
}

func wantMessages(t *testing.T, name string, sink *captureHandler, want ...string) {
	t.Helper()
	got := messagesOf(sink.snapshot())
	if len(got) != len(want) {
		t.Fatalf("%s: records = %v, want %v", name, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: records = %v, want %v", name, got, want)
		}
	}
}

// Each floor shows itself and everything above it from an unselected module.
func TestFloorShowsItsLevelAndAbove(t *testing.T) {
	cases := []struct {
		floor slog.Level
		want  []string
	}{
		{LevelTrace, []string{"trace", "debug", "info", "warn", "error"}},
		{slog.LevelDebug, []string{"debug", "info", "warn", "error"}},
		{slog.LevelInfo, []string{"info", "warn", "error"}},
		{slog.LevelWarn, []string{"warn", "error"}},
		{slog.LevelError, []string{"error"}},
	}
	for _, tc := range cases {
		sink := new(captureHandler)
		h := New(sink)
		h.SetLevel(tc.floor)
		emitLadder(slog.New(h), "unselected")
		wantMessages(t, LevelName(tc.floor), sink, tc.want...)
	}
}

// The default floor is warn.
func TestDefaultFloorIsWarn(t *testing.T) {
	sink := new(captureHandler)
	emitLadder(slog.New(New(sink)), "unselected")
	wantMessages(t, "default", sink, "warn", "error")
}

// A module named in debugModules (or its dotted ancestor) reaches DEBUG under any
// floor, but not TRACE; a stranger gets neither.
func TestNamedModuleReachesDebugUnderAnyFloor(t *testing.T) {
	for _, floor := range []slog.Level{slog.LevelWarn, slog.LevelError} {
		sink := new(captureHandler)
		h := New(sink)
		h.SetLevel(floor)
		h.SetModules([]string{"palace"})
		logger := slog.New(h)
		emitLadder(logger, "palace.toolface")
		emitLadder(logger, "palace2")
		if floor == slog.LevelWarn {
			wantMessages(t, "warn floor", sink, "debug", "info", "warn", "error", "warn", "error")
		} else {
			wantMessages(t, "error floor", sink, "debug", "info", "warn", "error", "error")
		}
	}
}

// INFO is not dropped for modules outside the list once the floor is info.
func TestInfoFloorShowsInfoRegardlessOfModuleList(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelInfo)
	h.SetModules([]string{"bridge"})
	logger := slog.New(h)
	logger.Info("other module info", AttrModule, "browser")
	logger.Debug("other module debug", AttrModule, "browser")
	wantMessages(t, "info floor", sink, "other module info")
}

// `all` lowers every module to DEBUG, never to TRACE.
func TestAllSentinelReachesDebugNotTrace(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetModules([]string{"all"})
	emitLadder(slog.New(h), "anything")
	wantMessages(t, "all", sink, "debug", "info", "warn", "error")
}

// A receipt is an ordinary record of its level: at the WARN default an INFO
// receipt does not print; at an INFO floor it does; a debug receipt needs debug.
func TestReceiptsFollowTheirLevelLikeAnyRecord(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelWarn)
	logger := slog.New(h)
	logger.Info("info receipt", AttrModule, "unselected", AttrReceipt, true)
	logger.Debug("debug receipt", AttrModule, "unselected", AttrReceipt, true)
	logger.Warn("warning", AttrModule, "unselected")
	logger.Info("ordinary", AttrModule, "unselected")
	wantMessages(t, "receipts at warn", sink, "warning")
	h.SetLevel(slog.LevelInfo)
	logger.Info("info receipt again", AttrModule, "unselected", AttrReceipt, true)
	logger.Debug("debug receipt again", AttrModule, "unselected", AttrReceipt, true)
	wantMessages(t, "receipts at info", sink, "warning", "info receipt again")
}

// ModuleEnabled mirrors the same rule for pre-record capture gates.
func TestModuleEnabledFollowsAdmit(t *testing.T) {
	h := New()
	if h.ModuleEnabled("browser", slog.LevelDebug) {
		t.Fatal("debug enabled for unselected module at the warn floor")
	}
	h.SetModules([]string{"browser"})
	if !h.ModuleEnabled("browser.dom", slog.LevelDebug) || h.ModuleEnabled("browser", LevelTrace) {
		t.Fatal("named module must enable debug but not trace")
	}
	h.SetLevel(LevelTrace)
	if !h.ModuleEnabled("other", LevelTrace) {
		t.Fatal("trace floor must enable trace everywhere")
	}
}

func TestParseLevelAndName(t *testing.T) {
	for _, name := range []string{"trace", "debug", "info", "warn", "error"} {
		level, err := ParseLevel(name)
		if err != nil || LevelName(level) != name {
			t.Fatalf("ParseLevel(%q) = %v, %v; name %q", name, level, err, LevelName(level))
		}
	}
	if _, err := ParseLevel("warning"); err == nil {
		t.Fatal("ParseLevel accepted an unknown name")
	}
}
