package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedProviderChange is a candidate owned by one ConfigAuthority. It stays
// as prepared, except that publication adds the folders rule links were
// followed to meanwhile (keepFollowedFolders).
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

// PrepareProviderChange lays state over the live settings. expected is the
// revision the caller derived state from; it becomes the candidate's prior
// revision. Preparation never refuses because settings moved on: provider
// commands are deltas the activation coordinator re-applies to the live state,
// and the one exact check is at publication (ApplyPreparedProviderCommand),
// under the write lock, where the runtime candidate is bound to that revision.
// Optional requestLimits is an explicit complete policy replacement,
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
	if expected == 0 {
		return nil, configError(seam.CodeConfigInvalid, "provider_base_revision_missing", "The provider change names no settings revision to build on.")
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
