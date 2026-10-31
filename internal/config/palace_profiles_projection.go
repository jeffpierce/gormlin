package config

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PalaceProfilesProjection reads the native Palace registry for the existing
// configuration view. The stored field remains an edit/import projection.
type PalaceProfilesProjection func(context.Context) ([]seam.PalaceProfile, uint64, error)

// PalaceProfilesWriter applies an explicit configuration edit to the current
// native Palace owner.
type PalaceProfilesWriter func(context.Context, []seam.PalaceProfile) error

// BindPalaceProfiles replaces the one active native profile owner. Its release
// closure clears only the binding it installed, so an older owner's shutdown
// cannot detach a newer owner after a retry.
func (a *Authority) BindPalaceProfiles(read PalaceProfilesProjection, write PalaceProfilesWriter) (func(), error) {
	if a == nil || read == nil || write == nil {
		return nil, errors.New("configuration Palace profile binding is unavailable")
	}
	a.palaceProfilesBindingMu.Lock()
	a.mu.Lock()
	a.palaceProfilesBindingID++
	if a.palaceProfilesBindingID == 0 {
		a.palaceProfilesBindingID++
	}
	id := a.palaceProfilesBindingID
	a.palaceProfilesProjection = read
	a.palaceProfilesWriter = write
	a.palaceProfilesLastConfig = seam.ClonePalaceProfiles(a.config.PalaceProfiles)
	a.palaceProfilesLastNative = nil
	a.palaceProfilesNativeValid = false
	bindConsumer := !a.palaceProfilesConsumerBound
	a.palaceProfilesConsumerBound = true
	a.mu.Unlock()
	if bindConsumer {
		a.SubscribeConsumer("palace-native-profile-catalog", a.applyPalaceProfilesConsumer)
	}
	a.palaceProfilesBindingMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			a.palaceProfilesBindingMu.Lock()
			defer a.palaceProfilesBindingMu.Unlock()
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.palaceProfilesBindingID != id {
				return
			}
			a.palaceProfilesBindingID++
			a.palaceProfilesProjection = nil
			a.palaceProfilesWriter = nil
			a.palaceProfilesLastConfig = nil
			a.palaceProfilesLastNative = nil
			a.palaceProfilesNativeValid = false
		})
	}, nil
}

// PalaceProfilesConfigInput returns the raw config edit/import value, without
// the active native registry projection. Composition uses it only for the
// one-time legacy import; readers should use Read or Current.
func (a *Authority) PalaceProfilesConfigInput() []seam.PalaceProfile {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return seam.ClonePalaceProfiles(a.config.PalaceProfiles)
}

func (a *Authority) projectPalaceProfiles(ctx context.Context, snapshot *Snapshot) error {
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	a.mu.RLock()
	read := a.palaceProfilesProjection
	a.mu.RUnlock()
	if read == nil {
		return nil
	}
	profiles, _, err := read(ctx)
	if err != nil {
		return err
	}
	snapshot.Config.PalaceProfiles = seam.ClonePalaceProfiles(profiles)
	a.mu.Lock()
	a.palaceProfilesLastNative = seam.ClonePalaceProfiles(profiles)
	a.palaceProfilesNativeValid = true
	a.mu.Unlock()
	return nil
}

// The configuration consumer detects edits against the last config value it
// observed, not against the native catalog. That prevents an unrelated edit
// from copying an older stored projection over a newer native registry.
func (a *Authority) applyPalaceProfilesConsumer(snapshot Snapshot) error {
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	a.mu.RLock()
	write := a.palaceProfilesWriter
	last := seam.ClonePalaceProfiles(a.palaceProfilesLastConfig)
	a.mu.RUnlock()
	if write == nil || !seam.PalaceProfilesChanged(last, snapshot.Config.PalaceProfiles) {
		return nil
	}
	if err := write(context.Background(), snapshot.Config.PalaceProfiles); err != nil {
		return err
	}
	a.mu.Lock()
	a.palaceProfilesLastConfig = seam.ClonePalaceProfiles(snapshot.Config.PalaceProfiles)
	a.mu.Unlock()
	return nil
}
