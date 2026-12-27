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
	// AttrReceipt marks a record as an operation receipt. It is an ordinary\n	// record of its level: no floor exemption, so at the WARN default an INFO\n	// receipt does not print.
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
	hold      *bootHold // boot_hold.go; shared by every derived handler

	module    string
	hasModule bool
	receipt   bool

	root []slog.Handler // the sinks New was given, before any WithAttrs or WithGroup
	ops  []handlerOp    // the WithAttrs and WithGroup calls since, in order (unit_view.go)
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
	level.Store(int32(slog.LevelWarn))
	return &Handler{next: sinks, selection: selection, level: level, hold: &bootHold{}, root: sinks}
}

// SetLevel changes the minimum record level for every derived handler (default
// warn). Debug records of modules named in debugModules (or ll) are
// admitted below it; see admit.
func (h *Handler) SetLevel(level slog.Level) {
	h.level.Store(int32(level))
}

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
	}
	r.Attrs(func(attr slog.Attr) bool {
		state.apply(attr)
		return true
	})

	noticed := state.noticed && r.Level == slog.LevelWarn
	if noticed {
		r = lowerNoticed(r)
	}
	if !state.hasModule {
		// A missing module is itself a diagnostic defect. Keep the original
		// record (never drop it), and emit one warning describing the defect.
		h.warnMissingModule(ctx, r.Message)
	} else if !h.admit(state, r.Level) && !CrashEvidence(r.Message) && !everyLevelRecord(ctx) && !noticed {
		return h.hold.keep(ctx, h, r, state) // held only while the boot waits for the configured level
	}

	return h.forward(ctx, r)
}

// admit decides one record with a module attribute against the standard level
// ladder trace < debug < info < warn < error. A record passes when ANY of:
//
//  1. level >= the floor (SetLevel; default warn). This is the ordinary rule: at
//     the default, warnings and errors; at info, plain INFO from every module
//     too, whether or not the module is in debugModules. A record marked
//     receipt=true gets no exemption: at the WARN default receipts do not print.
//  2. level >= Debug and its module (or a dotted ancestor) is named in
//     debugModules, or the `all` sentinel is set. Naming a module IS the request
//     for its debug records, so a higher floor must not withdraw them.
//
// Trace sits below Debug, so it passes only when the floor is trace.
func (h *Handler) admit(state filterState, level slog.Level) bool {
	if level >= slog.Level(h.level.Load()) {
		return true
	}
	if level < slog.LevelDebug {
		return false
	}
	selection := h.selection.Load()
	if selection == nil {
		return false
	}
	return selection.all || selectionNames(selection, state.module)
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
	module    string
	hasModule bool
	receipt   bool
	noticed   bool // an open notice reports this record's cause (ring_notice.go)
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
	case AttrReceipt:
		value := attr.Value.Resolve()
		s.receipt = value.Kind() == slog.KindBool && value.Bool()
	case "cause", "error_cause":
		value := attr.Value.Resolve()
		s.noticed = s.noticed || value.Kind() == slog.KindString && value.String() == NoticedCause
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
		hold:      h.hold,
		module:    h.module,
		hasModule: h.hasModule,
		receipt:   h.receipt,
		root:      h.root,
		ops:       withOp(h.ops, handlerOp{attrs: append([]slog.Attr(nil), attrs...)}),
	}
	for i, sink := range h.next {
		if sink != nil {
			clone.next[i] = sink.WithAttrs(attrs)
		}
	}
	state := filterState{module: clone.module, hasModule: clone.hasModule, receipt: clone.receipt}
	for _, attr := range attrs {
		state.apply(attr)
	}
	clone.module = state.module
	clone.hasModule = state.hasModule
	clone.receipt = state.receipt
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
		hold:      h.hold,
		module:    h.module,
		hasModule: h.hasModule,
		receipt:   h.receipt,
		root:      h.root,
		ops:       withOp(h.ops, handlerOp{group: name}),
	}
	for i, sink := range h.next {
		if sink != nil {
			clone.next[i] = sink.WithGroup(name)
		}
	}
	return clone
}
