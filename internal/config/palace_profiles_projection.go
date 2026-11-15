package config

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrPalaceProfilesUninitialized means no effective native registry exists yet.
// Other read failures never authorize importing saved settings over a catalog.
var ErrPalaceProfilesUninitialized = errors.New("Palace native profile catalog is not initialized")

type PalaceProfilesProjection func(context.Context) ([]seam.PalaceProfile, uint64, error)
type PalaceProfilesWriter func(context.Context, []seam.PalaceProfile) error
type PalaceProfilesRetryWriter func(context.Context, []seam.PalaceProfile, uint64, bool) error

type PalaceProfilesRecovery struct {
	Initialize PalaceProfilesWriter
	Retry      PalaceProfilesRetryWriter
}

// All binding fields are protected by palaceProfilesBindingMu. Native callbacks
// must not call back into this Authority. No config mutex is held during I/O.
type palaceProfileBinding struct {
	id                       uint64
	read                     PalaceProfilesProjection
	write, initialize        PalaceProfilesWriter
	retry                    PalaceProfilesRetryWriter
	lastConfig, lastNative   []seam.PalaceProfile
	nativeRevision, intent   uint64
	nativeValid, nativeReady bool
	pending, explicit        bool
	readCause, applyCause    string
	nextRetry                time.Time
	retryGuard, retryReady   bool
	retryRevision            uint64
}

// BindPalaceProfiles installs one exact owner. Optional initialization must be
// conditional on the native registry still being uninitialized, never replace it.
func (a *Authority) BindPalaceProfiles(read PalaceProfilesProjection, write PalaceProfilesWriter, recovery ...PalaceProfilesRecovery) (func(), error) {
	if a == nil || read == nil || write == nil || len(recovery) > 1 {
		return nil, errors.New("configuration Palace profile binding is unavailable")
	}
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	if a.palaceProfilesClosed {
		return nil, errors.New("configuration authority closed")
	}
	a.mu.RLock()
	b := &palaceProfileBinding{read: read, write: write,
		lastConfig: seam.ClonePalaceProfiles(a.config.PalaceProfiles), intent: a.palaceProfilesIntent}
	a.mu.RUnlock()
	a.palaceProfilesNextBindingID++
	b.id = a.palaceProfilesNextBindingID
	if len(recovery) == 1 {
		b.initialize, b.retry = recovery[0].Initialize, recovery[0].Retry
	}
	a.palaceProfilesBinding = b
	if !a.palaceProfilesConsumerBound {
		a.palaceProfilesConsumerBound = true
		a.SubscribeConsumer("palace-native-profile-catalog", a.applyPalaceProfilesConsumer)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			a.palaceProfilesBindingMu.Lock()
			defer a.palaceProfilesBindingMu.Unlock()
			// The lock joins every native read/write before the Store closes.
			if a.palaceProfilesBinding == b {
				a.palaceProfilesBinding = nil
			}
		})
	}, nil
}

func (a *Authority) closePalaceProfiles() {
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	a.palaceProfilesClosed = true
	a.palaceProfilesBinding = nil
}

// PalaceProfilesConfigInput is the raw desired edit/import value, never native
// effective routing. Composition uses it only for conditional legacy import.
func (a *Authority) PalaceProfilesConfigInput() []seam.PalaceProfile {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return seam.ClonePalaceProfiles(a.config.PalaceProfiles)
}

// projectPalaceProfiles always supplies an effective view or explicit unavailable
// status. Reconciliation uses the current desired snapshot, not a caller's older
// view. Current observes only; Read may retry a known pending effect.
func (a *Authority) projectPalaceProfiles(ctx context.Context, snapshot *Snapshot, retry bool) error {
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	desired := seam.ClonePalaceProfiles(snapshot.Config.PalaceProfiles)
	if desired == nil {
		desired = []seam.PalaceProfile{}
	}
	snapshot.Config.PalaceProfiles = []seam.PalaceProfile{}
	snapshot.Config.palaceProfilesLegacyDigest = ""
	status := seam.PalaceProfileStatus{Desired: desired, NativeState: "unavailable", Cause: "native_owner_unbound"}
	if validatePalaceProfiles(desired) != nil {
		status.Cause = "saved_profiles_invalid"
	}
	b := a.palaceProfilesBinding
	if b == nil {
		snapshot.PalaceProfileStatus = status
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.observe(ctx)
	if retry {
		a.reconcilePalaceProfilesLocked(ctx, b)
	}
	if b.nativeValid {
		snapshot.Config.PalaceProfiles = seam.ClonePalaceProfiles(b.lastNative)
		if snapshot.Config.PalaceProfiles == nil {
			snapshot.Config.PalaceProfiles = []seam.PalaceProfile{}
		}
		status.NativeState, status.NativeRevision = "last_known", b.nativeRevision
	}
	if b.nativeReady {
		status.NativeState = "available"
		status.DesiredMatchesEffective = !seam.PalaceProfilesChanged(desired, b.lastNative)
	}
	status.ApplyPending, status.Cause = b.pending, b.cause(desired)
	snapshot.PalaceProfileStatus = status
	return b.effectError(desired)
}

// Consumer cache delivery is not retry ownership. The same binding also owns
// throttled Read reconciliation, and explicit same-value saves advance intent.
func (a *Authority) applyPalaceProfilesConsumer(_ Snapshot) error {
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	b := a.palaceProfilesBinding
	if b == nil {
		return nil
	}
	b.observe(context.Background())
	a.reconcilePalaceProfilesLocked(context.Background(), b)
	return b.effectError(b.lastConfig)
}
