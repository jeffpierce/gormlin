package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Diagnostic answers from host-owned state only: it takes a.mu, reads the
// actual queued FIFO depth, and returns. It never calls an adapter, a resolver, or the store, so a
// wedged provider call cannot block a diagnostic read
// (browser-host-admission.v1.md rule A3, adapted to messaging admission).
func (a *Authority) Diagnostic(ctx context.Context) (seam.DiagnosticSnapshot, error) {
	a.mu.Lock()
	depth := a.queuedCount
	last := a.lastObserved
	a.mu.Unlock()

	return seam.DiagnosticSnapshot{
		CapturedAt: time.Now().UTC(),
		QueueDepths: map[seam.AdmissionLane]seam.QueueDepth{
			// Cancel and diagnostic are answered synchronously and never queue
			// behind command work. Bound zero denotes the unbounded command FIFO.
			seam.LaneCommand:    {Lane: seam.LaneCommand, Bound: 0, Depth: depth},
			seam.LaneCancel:     {Lane: seam.LaneCancel, Bound: 0, Depth: 0},
			seam.LaneDiagnostic: {Lane: seam.LaneDiagnostic, Bound: 0, Depth: 0},
		},
		LastOperation:  last,
		Ledger:         nil, // MessageStore hides the ledger; F01's message authority never opens it directly.
		ConfigRevision: a.configRevision,
		// EnabledDebugModules and CredentialResolvers are not this
		// authority's state: the CLI/config leaf owns debug selection, and a
		// resolver outcome is only known once Resolve is actually called,
		// which Diagnostic must not trigger speculatively.
		EnabledDebugModules: nil,
		CodexBinary:         seam.CodexBinaryInfo{},
		CredentialResolvers: nil,
	}, nil
}
