package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedProviderChange is an immutable candidate owned by one ConfigAuthority.
// It does not activate a runtime or prove that a credential was qualified.
// Only the activation coordinator may compose it with prepared credentials and
// a runtime candidate, then publish exactly once.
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
// combined snapshot and the public configuration receipt in one step.
func (a *Authority) PrepareProviderChangeFromControl(ctx context.Context, expected uint64, state ProviderState, requestLimits *[]seam.RequestLimitRule, control *PreparedControlChange) (*PreparedProviderChange, error) {
	return a.prepareProviderChange(ctx, expected, state, requestLimits, control)
}

func (a *Authority) prepareProviderChange(ctx context.Context, expected uint64, state ProviderState, requestLimits *[]seam.RequestLimitRule, control *PreparedControlChange) (*PreparedProviderChange, error) {
	if a == nil || a.homes == nil {
		return nil, credentialConfigMismatch("provider_homes_required")
	}
	_, err := a.Read(ctx)
	if err != nil {
		return nil, err
	}
	// Read observes local effects; preparation must retain the saved desired
	// profiles, not copy their native effective projection back into settings.
	prior, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	if expected == 0 || prior.Revision != expected {
		return nil, configError(seam.CodeConfigStale, "provider_revision_changed", "Provider settings changed. Refresh before preparing this change.")
	}
	snapshot := prior
	if control != nil {
		if control.authority != a || control.next == nil || control.next.Revision != expected+1 {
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
	if control == nil {
		snapshot.Revision = expected + 1
		snapshot.Source = "" // Matches provider-only publishLocked's source.
	}
	return &PreparedProviderChange{authority: a, expected: expected, next: cloneSnapshot(snapshot), control: control}, nil
}

// ApplyPreparedProvider saves and publishes a provider candidate. The
// change is live when this returns, so the caller undoes its own work if a later step fails.
func (a *Authority) ApplyPreparedProvider(ctx context.Context, candidate *PreparedProviderChange) (uint64, error) {
	if a == nil || a.homes == nil || candidate == nil || candidate.authority != a {
		return 0, credentialConfigMismatch("provider_candidate_owner")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	// This candidate carries the whole provider state. Publishing it over a
	// newer revision would silently drop whatever that revision added, so this
	// compare stays until the whole-state-versus-delta ruling (S4-3). Unlike the
	// generic gate it says plainly what happened and logs both revisions.
	if live := a.Current().Revision; live != candidate.expected {
		if a.log != nil {
			a.log.Info("provider publication refused: provider candidate is older than the live settings", "module", "config",
				"prepared_revision", candidate.expected, "live_revision", live, "cause", "provider_revision_changed")
		}
		return 0, configError(seam.CodeConfigStale, "provider_revision_changed", "Another change to providers landed first, so your edit was not applied. Open Providers and make it again.")
	}
	if err := a.publishLocked(candidate.next, ""); err != nil {
		return 0, err
	}
	return candidate.next.Revision, nil
}
