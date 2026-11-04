package diag

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// AttrModule identifies the debug module that emitted a record.
	AttrModule = "module"
	// AttrReceipt marks a record as a required operation receipt.
	AttrReceipt = "receipt"
)

const missingModuleMessage = "diagnostic record missing module attribute"

type moduleSelection struct {
	all     bool
	enabled map[string]struct{}
}

// Handler filters diagnostic records before fanning them out to its sinks.
// Selection is shared by handlers returned from WithAttrs and WithGroup, so a
// live SetModules update takes effect for existing loggers as well as the root.
type Handler struct {
	next      []slog.Handler
	selection *atomic.Pointer[moduleSelection]
	level     *atomic.Int32

	module    string
	hasModule bool
	receipt   bool

	correlation string
}

// The warning is process-wide rather than per Handler: constructing more than
// one logger must not turn one missing-module defect into repeated noise.
var missingModuleWarning sync.Once

// New returns a diagnostic handler that fans passing records to next.
func New(next ...slog.Handler) *Handler {
	selection := &atomic.Pointer[moduleSelection]{}
	selection.Store(&moduleSelection{enabled: make(map[string]struct{})})

	sinks := make([]slog.Handler, len(next))
	copy(sinks, next)
	level := &atomic.Int32{}
	level.Store(int32(slog.LevelInfo))
	return &Handler{next: sinks, selection: selection, level: level}
}

// SetLevel changes the minimum ordinary record level for every derived handler.
// Warnings, errors, and receipt records remain retained below it so required
// operation evidence is never hidden by an operator preference, and a module
// NAMED by --debug is likewise exempt — see admit, rules 3 and 4. The floor
// therefore applies to exactly one case: records reaching the sinks through the
// `all` sentinel, which names no module and has no narrower control.
func (h *Handler) SetLevel(level slog.Level) { h.level.Store(int32(level)) }

// SetModules atomically replaces the enabled debug-module selection. The
// caller's slice is copied into an immutable map before it becomes visible to
// Handle. The sentinel "all" enables every module.
func (h *Handler) SetModules(mods []string) {
	selection := &moduleSelection{enabled: make(map[string]struct{}, len(mods))}
	for _, module := range mods {
		if module == "all" {
			selection.all = true
			break
		}
		selection.enabled[module] = struct{}{}
	}
	h.selection.Store(selection)
}

// Enabled deliberately defers filtering until Handle, because slog calls
// Enabled before it has built record attributes supplied at the log site.
func (*Handler) Enabled(context.Context, slog.Level) bool { return true }

// ModuleEnabled allows expensive diagnostic capture to use the same live
// selection as Handle, before constructing a record or retaining payloads.
func (h *Handler) ModuleEnabled(module string, level slog.Level) bool {
	return h.admit(filterState{module: module, hasModule: true}, level)
}

// Handle filters r and forwards every passing record to each enabled sink.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	state := filterState{
		module:    h.module,
		hasModule: h.hasModule,
		receipt:   h.receipt,

		correlation: h.correlation,
	}
	r.Attrs(func(attr slog.Attr) bool {
		state.apply(attr)
		return true
	})

	if !state.hasModule {
		// A missing module is itself a diagnostic defect. Keep the original
		// record (never drop it), and emit one warning describing the defect.
		h.warnMissingModule(ctx, r.Message)
	} else if !h.admit(state, r.Level) {
		return nil
	}

	if state.correlation != "" && r.Level < slog.LevelWarn && !state.receipt && polls.hold(h, ctx, r, state.correlation) {
		return nil
	}
	return h.forward(ctx, r)
}

// admit decides one record with a module attribute. Four rules, in order:
//
//  1. A required operation receipt at Info or above is never filtered.
//     CLAUDE.md: "Warnings, errors, and required durable operation receipts
//     remain available without debug." A Debug record is debug output whatever
//     it is marked, so it follows rule 3 and 4 instead.
//  2. A warning or an error is never filtered, for the same reason.
//  3. A module NAMED by --debug (directly, or as the ancestor of a dotted
//     descendant) passes at EVERY level, Debug included. Naming a module IS the
//     request for its debug records, so the global LoggingLevel floor must not
//     silently withdraw what the selection asked for.
//  4. The `all` sentinel passes at or above that floor. `all` names no module
//     (CLAUDE.md makes it "only as an explicit opt-in"), so the floor is the one
//     volume control a blanket selection still has, and LoggingLevel keeps
//     meaning something.
//
// Anything else — an ordinary record from a module nobody selected — is dropped.
//
// Rule 3 is the fix for the level-floor defect r79 and r80 both hit on the
// unreadable-transcript leg (docs/claude-code-palace-witness-r80-2026-09-22.md;
// docs/claude-code-palace-2e-result-2026-09-22.md "internal/diag/handler.go
// owner"). The previous condition required a record to clear the floor AND come
// from a selected module, so `--debug=palace.toolface` produced nothing at Debug
// under the default Info floor: the operator selected a module and observed
// silence, which is the one thing a debug flag must never do.
func (h *Handler) admit(state filterState, level slog.Level) bool {
	if (state.receipt && level >= slog.LevelInfo) || level >= slog.LevelWarn {
		return true
	}
	selection := h.selection.Load()
	if selection == nil {
		return false
	}
	if selectionNames(selection, state.module) {
		return true
	}
	return selection.all && level >= slog.Level(h.level.Load())
}

func (h *Handler) warnMissingModule(ctx context.Context, message string) {
	missingModuleWarning.Do(func() {
		warning := slog.NewRecord(time.Now(), slog.LevelWarn, missingModuleMessage, 0)
		// Name the record so the defect can be found without reading code.
		warning.AddAttrs(slog.String(AttrModule, ""), slog.String("record_message", message))
		_ = h.forward(ctx, warning)
	})
}

// selectionNames reports whether --debug named this module explicitly. A selected
// module enables its dotted descendants, so provider.codex covers
// provider.codex.managed and browser covers browser.dom. Only registered names
// can be selected; a descendant needs no registration.
func selectionNames(selection *moduleSelection, module string) bool {
	for name := module; name != ""; {
		if has(selection.enabled, name) {
			return true
		}
		cut := strings.LastIndexByte(name, '.')
		if cut < 0 {
			break
		}
		name = name[:cut]
	}
	return false
}

func (h *Handler) forward(ctx context.Context, r slog.Record) error {
	var firstErr error
	for _, sink := range h.next {
		if sink == nil || !sink.Enabled(ctx, r.Level) {
			continue
		}
		if err := sink.Handle(ctx, r); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func has(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

type filterState struct {
	module      string
	hasModule   bool
	receipt     bool
	correlation string
}

func (s *filterState) apply(attr slog.Attr) {
	if attr.Key == "" {
		value := attr.Value.Resolve()
		if value.Kind() == slog.KindGroup {
			for _, nested := range value.Group() {
				s.apply(nested)
			}
		}
		return
	}

	switch attr.Key {
	case AttrModule:
		value := attr.Value.Resolve()
		s.hasModule = true
		s.module = ""
		if value.Kind() == slog.KindString {
			s.module = value.String()
		}
	case "correlation_id":
		if value := attr.Value.Resolve(); value.Kind() == slog.KindString {
			s.correlation = value.String()
		}
	case AttrReceipt:
		value := attr.Value.Resolve()
		s.receipt = value.Kind() == slog.KindBool && value.Bool()
	}
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	clone := &Handler{
		next:      make([]slog.Handler, len(h.next)),
		selection: h.selection,
		level:     h.level,
		module:    h.module,
		hasModule: h.hasModule,
		receipt:   h.receipt,

		correlation: h.correlation,
	}
	for i, sink := range h.next {
		if sink != nil {
			clone.next[i] = sink.WithAttrs(attrs)
		}
	}
	state := filterState{module: clone.module, hasModule: clone.hasModule, receipt: clone.receipt, correlation: clone.correlation}
	for _, attr := range attrs {
		state.apply(attr)
	}
	clone.module = state.module
	clone.hasModule = state.hasModule
	clone.receipt = state.receipt
	clone.correlation = state.correlation
	return clone
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	clone := &Handler{
		next:      make([]slog.Handler, len(h.next)),
		selection: h.selection,
		level:     h.level,
		module:    h.module,
		hasModule: h.hasModule,
		receipt:   h.receipt,

		correlation: h.correlation,
	}
	for i, sink := range h.next {
		if sink != nil {
			clone.next[i] = sink.WithGroup(name)
		}
	}
	return clone
}
