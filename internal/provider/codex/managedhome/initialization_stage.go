package managedhome

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Failed/cancelled private stages are preserved, never discovered as native
// homes, reused on guesswork, swept by age, or merged into an existing home.
func (m *Manager) initializedStage(ctx context.Context, h *Home, alias []byte) (stage string, err error) {
	if err = contextErr(ctx); err != nil {
		return "", err
	}
	nonce, err := newNonce()
	if err != nil {
		return "", resourceRetry("home_initialization_nonce_failed", err)
	}
	stage = filepath.Join(m.root, ".gormlin-preparing-"+h.affinity.HomeID+"-"+nonce)
	if err = os.Mkdir(stage, 0700); err != nil {
		return "", resourceRetry("home_initialization_stage_failed", err)
	}
	m.logInitialization(h, "private_stage", "created", nil)
	defer func() {
		if err != nil {
			m.logInitialization(h, "private_stage", "preserved", err)
		}
	}()
	lock, err := openExclusive(filepath.Join(stage, lockName))
	if err != nil {
		return stage, resourceRetry("home_initialization_lock_failed", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = lock.Close()
		}
	}()
	if err = contextErr(ctx); err != nil {
		return stage, err
	}
	if err = atomicWrite(filepath.Join(stage, manifestName), manifestBytes(h.manifestAffinity), false); err != nil {
		return stage, resourceRetry("home_initialization_manifest_failed", err)
	}
	if err = contextErr(ctx); err != nil {
		return stage, err
	}
	if len(alias) != 0 {
		if err = atomicWrite(filepath.Join(stage, storageAliasName), alias, false); err != nil {
			return stage, resourceRetry("home_initialization_alias_failed", err)
		}
	}
	staged := *h
	staged.path = stage
	if found, readErr := staged.inspectManifest(); readErr != nil || found != h.manifestAffinity {
		return stage, resourceCause("home_initialization_identity_conflict", readErr)
	}
	if err = syncInitializedDirectory(stage); err != nil {
		return stage, resourceRetry("home_initialization_sync_failed", err)
	}
	// On Windows the private lock must be closed for directory publication.
	// The account lock remains held. An existing home's lock is never closed.
	err = lock.Close()
	closed = true
	if err != nil {
		return stage, resourceRetry("home_initialization_close_failed", err)
	}
	return stage, contextErr(ctx)
}

func (m *Manager) publishNewHome(ctx context.Context, h *Home, alias []byte) error {
	stage, err := m.initializedStage(ctx, h, alias)
	if err != nil {
		return err
	}
	if err := contextErr(ctx); err != nil {
		return err
	}
	if err := checkedHomeMove(m.root, stage, h.path); err != nil {
		return err
	}
	if err := publishInitializedPath(stage, h.path); err != nil {
		return initializationPublicationError("home_publication_unavailable", err)
	}
	if err := syncInitializedDirectory(m.root); err != nil {
		return resourceRetry("home_publication_sync_pending", err)
	}
	m.logInitialization(h, "publish_home", "published", nil)
	return contextErr(ctx)
}

// Recover only the missing manifest of the locked inert candidate, or publish
// an alias into an already qualified metadata-only home. No temp is written in
// that final directory, and neither its directory nor its lock is moved.
func (m *Manager) publishHomeMetadata(ctx context.Context, h *Home, name string, alias []byte) error {
	if name != manifestName && name != storageAliasName {
		return resourceFailure("home_initialization_file_invalid")
	}
	stage, err := m.initializedStage(ctx, h, alias)
	if err != nil {
		return err
	}
	if err := contextErr(ctx); err != nil {
		return err
	}
	if err := nativeHomeDirectory(h.path); err != nil {
		return err
	}
	source, target := filepath.Join(stage, name), filepath.Join(h.path, name)
	if err := checkedHomeMove(m.root, source, target); err != nil {
		return err
	}
	if err := publishInitializedPath(source, target); err != nil {
		return initializationPublicationError("home_metadata_publication_unavailable", err)
	}
	if err := syncInitializedDirectory(h.path); err != nil {
		return resourceRetry("home_metadata_sync_pending", err)
	}
	return contextErr(ctx)
}

func initializationPublicationError(reason string, err error) error {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.managedhome" {
		return err
	}
	return resourceRetry(reason, err)
}
