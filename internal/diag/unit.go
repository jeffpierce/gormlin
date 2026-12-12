package diag

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Unit is one unit of work that ends in exactly one canonical event: one
// wide slog record written at the END of the work, from a defer, so a failure
// or a panic still writes it. It follows Stripe's canonical log lines and
// Charity Majors' structured events: one arbitrarily wide event per unit,
// correlated by one propagated trace id. Humans read the outcome and the
// effect; the causes stay in the event's fields.
//
// Use (the only supported shape, because End must be the deferred call
// itself for its recover to see a panic):
//
//	func (s *Service) Send(ctx context.Context, cmd seam.SendCommand) (err error) {
//		ctx, unit := diag.StartUnit(ctx, s.log, diag.UnitSpec{
//			Kind: "message.send", Module: seam.ModuleMessage,
//			OperationID: cmd.OperationID, TraceID: cmd.TraceID,
//		})
//		defer unit.End(&err)
//		stop := unit.Stage("dispatch")
//		err = s.dispatch(ctx, cmd)
//		stop()
//		if err == nil {
//			unit.SetEffect(seam.EffectCommitted) // after the effect is confirmed
//		}
//		return err
//	}
//
// A child unit started from that ctx inherits trace_id and operation_id and
// names this unit as parent_unit_id. trace_id is a W3C trace-id and unit_id a
// W3C span-id, so an OpenTelemetry exporter can be layered on through
// SetUnitListener without changing any call site.
//
// Building or writing the event can never change the work's result: End
// swallows every failure of its own and counts it (UnitStats).
type Unit struct {
	log      *slog.Logger
	kind     string
	module   seam.ModuleName
	traceID  string
	unitID   string
	parentID string
	opID     seam.OpaqueID
	conflict string // a supplied trace id that lost to the inherited one
	started  time.Time
	ended    atomic.Bool
	// ctx is the context the unit started under: at End its cancellation
	// cause says whether a cancelled unit was cancelled on request
	// (unit_cancel.go).
	ctx                     context.Context
	failureReportedByCaller bool

	mu      sync.Mutex
	outcome seam.UnitOutcome
	effect  seam.EffectState
	cause   seam.Cause
	stages  []unitStage
	counts  []unitCount
	fields  []slog.Attr
	dropped int
	// actionable: MarkOperatorActionable was called.
	actionable bool
	// durable: MarkDurable was called.
	durable bool
	// causeRef: the event SetCauseFrom named; SetCause clears it.
	causeRef string
	// written: this unit's own written failure, for FailureRef.
	written CauseRef
	// cancelReq: the request NoteCancelRequest recorded, for an owner whose
	// own context is not the one the request cancelled.
	cancelReq *seam.CancelRequest
}

// UnitSpec names a unit when it starts.
type UnitSpec struct {
	// Kind is the unit_kind: a stable dotted name such as "message.send".
	Kind string
	// Module is the registered debug module. Leave it empty when the logger
	// passed to StartUnit already carries a module attribute.
	Module seam.ModuleName
	// OperationID is inherited from the parent unit when empty.
	OperationID seam.OpaqueID
	// TraceID is used at a root when it is W3C-shaped (32 lowercase hex, not all
	// zero); otherwise a fresh one is minted. Under a parent the parent's wins and
	// a different supplied value is reported as trace_id_conflict: the value
	// when it is W3C-shaped, "<invalid>" otherwise.
	TraceID seam.OpaqueID
	// For reads whose owner records the operator-visible availability transition.
	// Keep the actual outcome and cause at INFO. Panics and unknown effects still page.
	FailureReportedByCaller bool
}

type unitKey struct{}

// StartUnit begins a unit and returns ctx carrying it. A nil ctx is treated as
// context.Background and a nil log as slog.Default.
func StartUnit(ctx context.Context, log *slog.Logger, spec UnitSpec) (context.Context, *Unit) {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	u := &Unit{log: log, kind: spec.Kind, module: spec.Module, opID: spec.OperationID,
		unitID: mintHexID(8), started: time.Now(), ctx: ctx, failureReportedByCaller: spec.FailureReportedByCaller}
	supplied := string(spec.TraceID)
	if parent := UnitFrom(ctx); parent != nil {
		u.traceID, u.parentID = parent.traceID, parent.unitID
		if u.opID == "" {
			u.opID = parent.opID
		}
		if supplied != "" && supplied != u.traceID {
			u.conflict = conflictText(supplied)
		}
	} else if ValidTraceID(supplied) {
		u.traceID = supplied
	} else {
		u.traceID = mintHexID(16)
		if supplied != "" {
			u.conflict = invalidTraceMarker
		}
	}
	return context.WithValue(ctx, unitKey{}, u), u
}

// UnitFrom returns the unit ctx carries, or nil.
func UnitFrom(ctx context.Context) *Unit {
	if ctx == nil {
		return nil
	}
	u, _ := ctx.Value(unitKey{}).(*Unit)
	return u
}

// TraceID is the unit's W3C trace-id (empty for a nil unit).
func (u *Unit) TraceID() string {
	if u == nil {
		return ""
	}
	return u.traceID
}

// UnitID is the unit's W3C span-id-shaped id (empty for a nil unit).
func (u *Unit) UnitID() string {
	if u == nil {
		return ""
	}
	return u.unitID
}

// ValidTraceID reports whether s is a W3C trace-id: 32 lowercase hex
// characters, not all zero. seam.NewOpaqueID mints exactly this shape.
func ValidTraceID(s string) bool { return validHexID(s, 32) }

func validHexID(s string, width int) bool {
	if len(s) != width {
		return false
	}
	zero := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '0':
		case c >= '1' && c <= '9', c >= 'a' && c <= 'f':
			zero = false
		default:
			return false
		}
	}
	return !zero
}

// mintHexID returns n random bytes as lowercase hex, never all zero.
// crypto/rand.Read does not fail on supported platforms (Go 1.24+).
func mintHexID(n int) string {
	b := make([]byte, n)
	for {
		_, _ = rand.Read(b)
		for _, x := range b {
			if x != 0 {
				return hex.EncodeToString(b)
			}
		}
	}
}

// invalidTraceMarker stands in trace_id_conflict for a supplied trace ID that
// is not W3C-shaped: the conflict is reported, the caller's text is not kept.
const invalidTraceMarker = "<invalid>"

// conflictText is what trace_id_conflict keeps of a supplied ID that lost to
// the parent's: the ID itself when it is W3C-shaped, so the two traces can be
// joined, and the marker otherwise.
func conflictText(supplied string) string {
	if ValidTraceID(supplied) {
		return supplied
	}
	return invalidTraceMarker
}
