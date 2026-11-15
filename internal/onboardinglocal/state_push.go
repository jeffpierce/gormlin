package onboardinglocal

import (
	"crypto/rand"
	"encoding/hex"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetStateChangeSink gives the manager the sink local model operation changes are pushed through.
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) {
	m.ensureStateDelivery().SetSink(sink)
}

func (m *Manager) ensureStateDelivery() *stateNotifier {
	m.stateDeliveryOnce.Do(func() { m.stateDelivery = newStateNotifier(m.log, setupStateScopeCapacity) })
	return m.stateDelivery
}

// changedOperation marks the scope reserved before the operation was admitted.
// A missing or released lease violates the owner invariant and cannot be
// replaced by a different scope after a mutation has already committed.
func (m *Manager) changedOperation(op *operation) {
	m.bumpSetupProjection()
	if op == nil || op.stateScope == nil || !op.stateScope.Mark() {
		panic("onboarding: operation state scope is not owned")
	}
}

// The empty scope is a separate literal scope, never a wildcard.
func (m *Manager) changedGlobal() {
	m.bumpSetupProjection()
	if !m.ensureStateDelivery().MarkGlobal() {
		panic("onboarding: global state scope is not owned")
	}
}

// Saturation is permanent: a wrapped epoch must never make an old cursor
// current. This is safe under m.mu and invokes no callbacks.
func (m *Manager) bumpSetupProjection() {
	for {
		value := m.setupProjectionEpoch.Load()
		if value == math.MaxUint64 || m.setupProjectionEpoch.CompareAndSwap(value, value+1) {
			return
		}
	}
}

func (m *Manager) setupProjectionVersion() (uint64, bool) {
	value := m.setupProjectionEpoch.Load()
	return value, value != math.MaxUint64
}

// setupProjectionSession binds cursors to this Manager, including across host
// restarts. Randomness failure makes pagination unavailable rather than unsafe.
func (m *Manager) setupProjectionSession() (string, bool) {
	m.setupProjectionOnce.Do(func() {
		var value [16]byte
		if _, err := rand.Read(value[:]); err == nil {
			m.setupProjectionID = hex.EncodeToString(value[:])
		}
	})
	return m.setupProjectionID, m.setupProjectionID != ""
}
