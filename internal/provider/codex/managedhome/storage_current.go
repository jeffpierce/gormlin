package managedhome

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Captured eagerly while preparing the Home. Path and manifest alone cannot
// distinguish Unix adoption replacing an unused current directory in place.
// This is an in-memory object identity, not a new persisted ownership record.
type directoryIdentity struct {
	device uint64
	file   uint64
	valid  bool
}

// CheckStoragePeer guards reuse after a broker's path/affinity key matched.
// Only immutable captured values are compared, so the broker can call this
// under its mutex. Its existing lease, or startup's lease check, owns the disk.
func (h *Home) CheckStoragePeer(peer *Home) error {
	if h == nil || h.manager == nil || peer == nil || peer.manager == nil {
		return resourceFailure("home_missing")
	}
	if !h.directory.valid || !peer.directory.valid {
		return resourceFailure("home_directory_identity_unobserved")
	}
	if h.affinity != peer.affinity || h.manifestAffinity != peer.manifestAffinity || h.directory != peer.directory {
		return h.storageChanged()
	}
	return nil
}

// Caller holds account preparation ownership. A Home is immutable: a changed
// alias, moved historical path or replaced directory requires a fresh explicit
// preparation, never silently retargeting an already admitted operation.
func (h *Home) checkStorageMapping() error {
	path, affinity := h.path, h.manifestAffinity
	var err error
	if h.affinity.LayoutVersion == 2 {
		path, affinity, err = h.manager.currentStoragePath(h.affinity)
	} else {
		path, affinity, err = h.manager.legacyExistingPath(h.affinity)
	}
	if err != nil {
		return err
	}
	if path != h.path || affinity != h.manifestAffinity {
		return h.storageChanged()
	}
	if !h.directory.valid {
		return resourceFailure("home_directory_identity_unobserved")
	}
	identity, err := observeHomeDirectory(h.path)
	if err != nil {
		return resourceCause("home_directory_identity_unavailable", err)
	}
	if identity != h.directory {
		return h.storageChanged()
	}
	return nil
}

func (h *Home) storageChanged() error {
	typed := resourceFailure("home_storage_changed").(seam.TypedError)
	typed.Retryability = seam.RetryReconcileFirst
	typed.Resumption = seam.ResumptionReconcileBeforeRetry
	typed.Presentation = seam.PresentationUserAction
	typed.Message = "The managed Codex home changed after preparation. Reprepare the same account's route or reopen its exact retained history before retrying; this operation was not redirected or started."
	h.manager.logInitialization(h, "validate_storage", "reprepare_required", typed)
	return typed
}

// Queue validation holds no scheduler mutex and grants no native ownership.
// The lease repeats the check while holding the account lock until it owns the
// final home lock and marker, closing the queue-to-launch race.
func (h *Home) validatePreparedStorage(ctx context.Context) error {
	if err := contextErr(ctx); err != nil {
		return err
	}
	if err := managedRoot(h.manager.root, false); err != nil {
		return err
	}
	lock, err := h.manager.lockPreparation(ctx, h.affinity)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := h.checkStorageMapping(); err != nil {
		return err
	}
	return contextErr(ctx)
}
