package diag

// handler_level_floor_test.go — the level-floor defect r79 and r80 both hit on
// the tool-face unreadable-transcript leg, and the rule that replaces it.
//
// W-native; no quarry provenance. Named split of handler_test.go at a behaviour
// boundary (CLAUDE.md's 300-line bound): handler_test.go covers module
// selection, propagation and receipts, this file covers the interaction between
// a selection and the global LoggingLevel floor.
//
// The observed failure: `--debug=<module>` selected a module, the module emitted
// its diagnostic at Debug, the global floor was Info (config.defaultLoggingLevel
// = "info"), and the record was dropped. The witness saw the degrade BEHAVIOUR
// but no correlated log line (docs/claude-code-palace-witness-r80-2026-09-22.md;
// docs/claude-code-palace-2e-result-2026-09-22.md lists it as a pre-existing
// internal/diag gap). Selecting a module and observing silence is the one thing
// a debug flag must never do, so a named module is now exempt from the floor.

import (
	"log/slog"
	"testing"
)

// messagesOf reads the messages that actually reached the sink, which is the only
// observable that matters here.
func messagesOf(records []slog.Record) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.Message)
	}
	return out
}

// The exact r79/r80 shape: one selected module at Debug under the default Info
// floor passes, and one unselected module at Debug under the same floor does not.
func TestSelectedModulePassesAtDebugUnderTheInfoFloor(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	// The floor a real boot installs from Config.LoggingLevel "info"
	// (cmd/gormlin/boot.go applyLoggingLevel). New already stores it; setting it
	// explicitly is what makes this row about the floor rather than the default.
	h.SetLevel(slog.LevelInfo)
	h.SetModules([]string{"palace.toolface"})
	logger := slog.New(h)

	logger.Debug("selected at debug", AttrModule, "palace.toolface")
	logger.Debug("unselected at debug", AttrModule, "browser")
	logger.Info("unselected at info", AttrModule, "browser")

	got := messagesOf(sink.snapshot())
	if len(got) != 1 || got[0] != "selected at debug" {
		t.Fatalf("records = %v, want exactly [selected at debug]: a module named by --debug must pass at Debug regardless of the Info floor, and an unselected module must pass at neither level",
			got)
	}
}

// A dotted descendant of a selected module is selected too, and is exempt for the
// same reason: palace covers palace.toolface, so selecting the family must not
// produce silence for the leaf that does the work.
func TestSelectedAncestorExemptsItsDescendantsFromTheFloor(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelInfo)
	h.SetModules([]string{"palace"})
	logger := slog.New(h)

	logger.Debug("descendant", AttrModule, "palace.toolface")
	logger.Debug("stranger", AttrModule, "palace2")

	got := messagesOf(sink.snapshot())
	if len(got) != 1 || got[0] != "descendant" {
		t.Fatalf("records = %v, want exactly [descendant]", got)
	}
}

// Raising the floor above Info must not withdraw a named module's records either:
// the operator asked for that module by name, and a level preference is not a
// retraction of an explicit selection.
func TestANamedModuleIsExemptFromAFloorAboveInfo(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelError)
	h.SetModules([]string{"bridge"})
	logger := slog.New(h)

	logger.Debug("named at debug", AttrModule, "bridge")
	logger.Info("named at info", AttrModule, "bridge")

	if got := messagesOf(sink.snapshot()); len(got) != 2 {
		t.Fatalf("records = %v, want both records from the named module", got)
	}
}

// The `all` sentinel names no module, so the floor is the one control it has left
// and keeps applying. This is what stops the fix above from making SetLevel dead
// state, and it is the pre-existing behaviour handler_test.go's `all` row relies
// on.
func TestTheAllSentinelStillReadsTheFloor(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelInfo)
	h.SetModules([]string{"all"})
	logger := slog.New(h)

	logger.Debug("all at debug", AttrModule, "anything")
	logger.Info("all at info", AttrModule, "anything")

	got := messagesOf(sink.snapshot())
	if len(got) != 1 || got[0] != "all at info" {
		t.Fatalf("records = %v, want exactly [all at info]: `all` names no module, so the floor is its only volume control", got)
	}

	// Lowering the floor is how an operator opts into Debug for a blanket
	// selection, and it takes effect live on the same handler.
	h.SetLevel(slog.LevelDebug)
	logger.Debug("all at debug after lowering", AttrModule, "anything")
	if got := messagesOf(sink.snapshot()); len(got) != 2 {
		t.Fatalf("records = %v, want the Debug record after the floor was lowered", got)
	}
}

// Receipts, warnings and errors stay exempt from both the floor and the selection,
// which is CLAUDE.md's "Warnings, errors, and required durable operation receipts
// remain available without debug". Asserted here because admit now decides all
// four rules in one place.
func TestReceiptsAndWarningsIgnoreBothTheFloorAndTheSelection(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(slog.LevelError)
	h.SetModules(nil)
	logger := slog.New(h)

	logger.Info("info receipt", AttrModule, "unselected", AttrReceipt, true)
	logger.Debug("debug receipt", AttrModule, "unselected", AttrReceipt, true)
	logger.Warn("warning", AttrModule, "unselected")
	logger.Error("error", AttrModule, "unselected")
	logger.Info("ordinary", AttrModule, "unselected")

	got := messagesOf(sink.snapshot())
	if len(got) != 3 || got[0] != "info receipt" || got[1] != "warning" || got[2] != "error" {
		t.Fatalf("records = %v, want [info receipt warning error]", got)
	}
}
