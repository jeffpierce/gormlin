package diag

import (
	"sync/atomic"
)

// UnitProcess is the process-wide identity every unit event carries. Boot sets
// it once (SetUnitProcess); until then those fields are written empty, which
// is itself visible in the event.
type UnitProcess struct {
	// SessionID is written as session_id only when non-empty. Leave it empty
	// when the logger units write through already carries session_id (boot.go
	// adds it with log.With), so the record does not name it twice.
	SessionID string
	// BuildCommit is the commit the running binary was built from.
	BuildCommit string
	// ConfigRevision reports the live configuration revision at the moment an
	// event is written. A nil func or a panicking one writes "".
	ConfigRevision func() string
}

var (
	unitProcess  atomic.Pointer[UnitProcess]
	unitSeq      atomic.Uint64
	unitListener atomic.Pointer[func(UnitEvent)]

	unitEmitFailures atomic.Uint64
	unitDoubleEnds   atomic.Uint64
)

// SetUnitProcess replaces the process identity unit events carry.
func SetUnitProcess(p UnitProcess) {
	unitProcess.Store(&p)
}

// SetUnitListener installs fn to receive every finished unit event after it
// is built, in addition to the slog record (nil removes it). This is the
// transport seam: an OpenTelemetry exporter turns each UnitEvent into a span
// (TraceID, UnitID as span id, ParentUnitID, StartedAt, EndedAt, Outcome as
// status) without any call site changing. fn runs on the finishing goroutine;
// a panic in it is swallowed and counted like any other emit failure.
func SetUnitListener(fn func(UnitEvent)) {
	if fn == nil {
		unitListener.Store(nil)
		return
	}
	unitListener.Store(&fn)
}

// UnitStats reports, since process start, how many unit events failed to
// build or write (the work's result was unaffected) and how many End calls
// arrived for a unit that had already ended (they wrote nothing).
func UnitStats() (emitFailures, doubleEnds uint64) {
	return unitEmitFailures.Load(), unitDoubleEnds.Load()
}

func currentUnitProcess() (session, commit, revision string) {
	p := unitProcess.Load()
	if p == nil {
		return "", "", ""
	}
	revision = func() (rev string) {
		defer func() {
			if recover() != nil {
				rev = ""
			}
		}()
		if p.ConfigRevision == nil {
			return ""
		}
		return boundText(p.ConfigRevision(), maxIDBytes)
	}()
	return boundText(p.SessionID, maxIDBytes), boundText(p.BuildCommit, maxIDBytes), revision
}
