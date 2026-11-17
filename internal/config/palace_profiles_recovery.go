package config

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Retry pacing bounds failed native I/O and receipts under frequent config reads.
// It is not a work timeout, retry quota or a persisted history.
const palaceProfilesRetryInterval = 5 * time.Second

func (b *palaceProfileBinding) observe(ctx context.Context) {
	profiles, revision, err := b.read(ctx)
	if err != nil {
		b.nativeReady = false
		b.readCause = palaceProfileCause("native_read", err)
		if errors.Is(err, ErrPalaceProfilesUninitialized) && b.initialize != nil {
			b.pending = true
		}
		return
	}
	b.lastNative, b.nativeRevision = seam.ClonePalaceProfiles(profiles), revision
	b.nativeValid, b.nativeReady, b.readCause = true, true, ""
	// A stopped revision-fenced retry is resolved when the native owner later
	// supplies that exact desired value. Only this conflict cause is discharged:
	// matching in-memory readback cannot settle arbitrary write uncertainty.
	if !b.pending && b.applyCause == "native_changed_before_retry" && !seam.PalaceProfilesChanged(b.lastConfig, b.lastNative) {
		b.applyCause = ""
	}
}

// The caller holds bindingMu, which also fences settings publication and owner
// replacement. Never acquire writeMu here; provider publication may hold it
// while observing Current. The only nested config lock is a short read of mu.
func (a *Authority) reconcilePalaceProfilesLocked(ctx context.Context, b *palaceProfileBinding) {
	a.mu.RLock()
	desired, revision, intent := seam.ClonePalaceProfiles(a.config.PalaceProfiles), a.revision, a.palaceProfilesIntent
	a.mu.RUnlock()
	if seam.PalaceProfilesChanged(b.lastConfig, desired) || intent > b.intent {
		b.lastConfig, b.intent = seam.ClonePalaceProfiles(desired), intent
		b.pending, b.explicit, b.applyCause = true, true, ""
		b.retryGuard = false
		b.nextRetry = time.Time{}
	}
	if !b.pending || time.Now().Before(b.nextRetry) || ctx.Err() != nil {
		return
	}
	if b.retryGuard && b.explicit {
		if b.nativeReady && !seam.PalaceProfilesChanged(desired, b.lastNative) {
			b.pending, b.explicit, b.applyCause = false, false, ""
			return
		}
		if !b.nativeReady && b.readCause != "native_uninitialized" {
			return // Cannot establish the native state against which retry was saved.
		}
		if b.retryReady && b.retryRevision == 0 {
			b.pending, b.explicit, b.applyCause = false, false, "native_revision_unavailable"
			return
		}
		if b.nativeReady != b.retryReady || (b.nativeReady && b.nativeRevision != b.retryRevision) {
			b.pending, b.explicit, b.applyCause = false, false, "native_changed_before_retry"
			return // Preserve a newer native edit; only an explicit re-save may replace it.
		}
	}
	b.nextRetry = time.Now().Add(palaceProfilesRetryInterval)
	if validatePalaceProfiles(desired) != nil {
		b.applyCause = "saved_profiles_invalid"
		return
	}
	write, phase := b.write, "native_write"
	if !b.explicit {
		write, phase = b.initialize, "native_initialize"
	} else if b.retryGuard {
		if b.retry == nil {
			return // This owner did not supply an atomic native revision check.
		}
		write = func(ctx context.Context, profiles []seam.PalaceProfile) error {
			return b.retry(ctx, profiles, b.retryRevision, b.retryReady)
		}
	}
	if write == nil {
		return
	}
	started := time.Now()
	b.retryReady, b.retryRevision = b.nativeReady, b.nativeRevision
	err := write(ctx, desired)
	attemptCause := ""
	if err == nil {
		b.pending, b.explicit, b.applyCause = false, false, ""
	} else {
		b.applyCause = palaceProfileCause(phase, err)
		attemptCause = b.applyCause
		b.retryGuard = true
		if errors.Is(err, seam.ErrPalaceProfileCatalogChanged) {
			b.pending, b.explicit = false, false
		}
	}
	// Failed native replacement restores its old in-memory catalog. Readback
	// establishes whether that old effect is actually observable, not presumed.
	b.observe(ctx)
	outcome := "applied"
	if err != nil || !b.nativeReady {
		outcome = "saved_not_effective"
	} else if seam.PalaceProfilesChanged(desired, b.lastNative) {
		outcome = "native_differs_from_saved"
	}
	if attemptCause == "native_changed_before_retry" && b.nativeReady && !seam.PalaceProfilesChanged(desired, b.lastNative) {
		outcome = "native_converged_after_retry_conflict"
	}
	a.log.Info("Palace profile configuration effect", "module", "config", "receipt", true,
		"binding_id", b.id, "revision", revision, "native_revision", b.nativeRevision,
		"phase", phase, "outcome", outcome, "native_available", b.nativeReady,
		"pending", b.pending, "cause", b.cause(desired), "attempt_cause", attemptCause,
		"elapsed_ms", time.Since(started).Milliseconds())
}

// PalaceProfilesRetryAt reports whether a saved Palace profile change has not
// reached the native catalog yet, and from when Read may try it again. The
// host's refresh reads again then; nothing else waits on a clock for it.
func (a *Authority) PalaceProfilesRetryAt() (time.Time, bool) {
	if a == nil {
		return time.Time{}, false
	}
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	b := a.palaceProfilesBinding
	if b == nil || !b.pending {
		return time.Time{}, false
	}
	return b.nextRetry, true
}

func (b *palaceProfileBinding) cause(desired []seam.PalaceProfile) string {
	if validatePalaceProfiles(desired) != nil {
		return "saved_profiles_invalid"
	}
	if b.applyCause != "" {
		return b.applyCause
	}
	if b.readCause != "" {
		return b.readCause
	}
	if b.pending {
		return "native_apply_pending"
	}
	if b.nativeReady && seam.PalaceProfilesChanged(desired, b.lastNative) {
		return "native_differs_from_saved"
	}
	return ""
}

func palaceProfileCause(phase string, err error) string {
	switch {
	case errors.Is(err, seam.ErrPalaceProfileCatalogChanged):
		return "native_changed_before_retry"
	case errors.Is(err, ErrPalaceProfilesUninitialized):
		return "native_uninitialized"
	case errors.Is(err, context.Canceled):
		return phase + "_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return phase + "_deadline"
	case errors.Is(err, os.ErrPermission):
		return phase + "_permission_denied"
	case errors.Is(err, os.ErrNotExist):
		return phase + "_path_missing"
	default:
		return phase + "_failed"
	}
}
