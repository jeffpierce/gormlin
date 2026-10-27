package config

import (
	"context"
	"math"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedProviderChange is an immutable candidate owned by one ConfigAuthority.
// It does not activate a runtime or prove that a credential was qualified.
// Only the activation coordinator may compose it with prepared credentials and
// a runtime candidate, then commit the shared transaction exactly once.
type PreparedProviderChange struct {
	authority *Authority
	expected  uint64
	next      Snapshot
	control   *PreparedControlChange
}

// Snapshot returns a copy for runtime preparation, never a live publication.
func (p *PreparedProviderChange) Snapshot() Snapshot {
	if p == nil {
		return Snapshot{}
	}
	return cloneSnapshot(p.next)
}

// PrepareProviderChange preserves non-provider settings from the exact expected
// revision. Optional requestLimits is an explicit complete policy replacement,
// needed when removing a binding that owns a request limit. Nil preserves rules.
// All validation and caller-owned slice copying happens before the write lane.
func (a *Authority) PrepareProviderChange(ctx context.Context, expected uint64, state ProviderState, requestLimits *[]seam.RequestLimitRule) (*PreparedProviderChange, error) {
	return a.prepareProviderChange(ctx, expected, state, requestLimits, nil)
}

// PrepareProviderChangeFromControl builds a provider candidate atop one
// already-prepared settings action. The provider activation later writes this
// combined snapshot and the public configuration receipt in the same transaction.
func (a *Authority) PrepareProviderChangeFromControl(ctx context.Context, expected uint64, state ProviderState, requestLimits *[]seam.RequestLimitRule, control *PreparedControlChange) (*PreparedProviderChange, error) {
	return a.prepareProviderChange(ctx, expected, state, requestLimits, control)
}

func (a *Authority) prepareProviderChange(ctx context.Context, expected uint64, state ProviderState, requestLimits *[]seam.RequestLimitRule, control *PreparedControlChange) (*PreparedProviderChange, error) {
	if a == nil || a.ledger == nil {
		return nil, credentialConfigMismatch("provider_homes_required")
	}
	prior, err := a.Read(ctx)
	if err != nil {
		return nil, err
	}
	if expected == 0 || prior.Revision != expected {
		return nil, configError(seam.CodeConfigStale, "provider_revision_changed", "Provider settings changed. Refresh before preparing this change.")
	}
	if expected >= math.MaxInt64 {
		return nil, credentialConfigMismatch("provider_revision_overflow")
	}
	snapshot := prior
	if control != nil {
		if control.authority != a || control.replay || control.next == nil || control.next.Revision != expected+1 {
			return nil, configError(seam.CodeConfigInvalid, "provider_control_candidate", "The joined settings candidate is unavailable.")
		}
		snapshot = cloneSnapshot(*control.next)
	}
	state = state.DeepCopy()
	if prior.Config.Providers == nil && (control == nil || snapshot.Config.ProviderOrigin == "") {
		snapshot.Config.ProviderOrigin = LegacyAdoptedProviderOrigin
	}
	snapshot.Config.Providers = &state
	if requestLimits != nil {
		snapshot.Config.RequestLimits = append([]seam.RequestLimitRule{}, (*requestLimits)...)
	}
	snapshot.Config, err = validateSnapshot(snapshot.Config)
	if err != nil {
		return nil, err
	}
	if err := a.validateBindingIdentityHistory(ctx, snapshot.Config); err != nil {
		return nil, err
	}
	if control == nil {
		snapshot.Revision = expected + 1
	}
	return &PreparedProviderChange{authority: a, expected: expected, next: cloneSnapshot(snapshot), control: control}, nil
}

// ApplyPreparedProviderTx saves and publishes a provider candidate. The
// transaction argument is unused (callers may pass nil). The change is live when
// this returns, so the caller undoes its own work if a later step fails.
func (a *Authority) ApplyPreparedProviderTx(ctx context.Context, _ *ledger.WriteTx, candidate *PreparedProviderChange) (uint64, error) {
	if a == nil || a.ledger == nil || candidate == nil || candidate.authority != a {
		return 0, credentialConfigMismatch("provider_candidate_owner")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if err := a.checkRevision(candidate.expected); err != nil {
		return 0, err
	}
	if err := a.validateBindingIdentityHistory(ctx, candidate.next.Config); err != nil {
		return 0, err
	}
	if err := a.publishLocked(candidate.next, ""); err != nil {
		return 0, err
	}
	return candidate.next.Revision, nil
}
