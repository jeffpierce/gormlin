package managedhome

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const storageAliasName = ".gormlin-codex-native-home.storage.json"

type storageAlias struct {
	LayoutVersion uint32                  `json:"layout_version"`
	CurrentHomeID string                  `json:"current_home_id"`
	Storage       seam.NativeHomeAffinity `json:"storage_affinity"`
}

// Current account identity can refer to an exact continuously locked v1 home
// on Windows. This private filesystem metadata is owned by the home manager;
// it is no credential qualification, source locator or second desired graph.
func (m *Manager) currentStoragePath(current seam.NativeHomeAffinity) (string, seam.NativeHomeAffinity, error) {
	currentPath := filepath.Join(m.root, current.HomeID)
	if _, err := os.Lstat(currentPath); errors.Is(err, os.ErrNotExist) {
		return currentPath, current, nil
	} else if err != nil {
		return "", seam.NativeHomeAffinity{}, resourceCause("home_path_unavailable", err)
	}
	if err := nativeHomeDirectory(currentPath); err != nil {
		return "", seam.NativeHomeAffinity{}, err
	}
	data, err := boundedRead(filepath.Join(currentPath, storageAliasName), maxManifestBytes)
	if errors.Is(err, os.ErrNotExist) {
		return currentPath, current, nil
	}
	if err != nil {
		return "", seam.NativeHomeAffinity{}, resourceRetry("home_storage_alias_unavailable", err)
	}
	var alias storageAlias
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&alias) != nil || decoder.Decode(&struct{}{}) != io.EOF || alias.LayoutVersion != 1 || alias.CurrentHomeID != current.HomeID || alias.Storage.LayoutVersion != 1 || alias.Storage.Validate() != nil || alias.Storage.AccountID != current.AccountID || alias.Storage.Namespace != current.Namespace {
		return "", seam.NativeHomeAffinity{}, resourceFailure("home_storage_alias_identity_conflict")
	}
	// The alias alone is not an initialization/ownership receipt. Preserve old
	// incomplete metadata instead of using it to bypass its missing manifest.
	manifest, err := boundedRead(filepath.Join(currentPath, manifestName), maxManifestBytes)
	if err != nil {
		return "", seam.NativeHomeAffinity{}, resourceCause("home_storage_alias_manifest_unavailable", err)
	}
	if found, err := decodeManifest(manifest); err != nil || found != current {
		return "", seam.NativeHomeAffinity{}, resourceFailure("home_storage_alias_identity_conflict")
	}
	physical := filepath.Join(m.root, alias.Storage.HomeID)
	if err := checkedHomeMove(m.root, currentPath, physical); err != nil {
		return "", seam.NativeHomeAffinity{}, err
	}
	return physical, alias.Storage, nil
}

// Caller holds the exact v1 lock and the account metadata lock. Older actors
// still discover and acquire that very same physical v1 lock pathname.
func (m *Manager) aliasLegacy(ctx context.Context, current seam.NativeHomeAffinity, old legacyHome) error {
	target := filepath.Join(m.root, current.HomeID)
	if err := checkedHomeMove(m.root, target, old.path); err != nil {
		return err
	}
	raw, err := json.Marshal(storageAlias{1, current.HomeID, old.affinity})
	if err != nil {
		return resourceCause("home_storage_alias_encode_failed", err)
	}
	metadata := &Home{manager: m, affinity: current, manifestAffinity: current, path: target}
	// A new metadata directory publishes the manifest AND alias together.
	lock, err := m.lockInitializedHome(ctx, metadata, true, raw)
	if err != nil {
		return err
	}
	defer lock.Close()
	entries, err := os.ReadDir(target)
	if err != nil {
		return resourceCause("home_contents_unavailable", err)
	}
	for _, entry := range entries {
		if entry.Name() != manifestName && entry.Name() != lockName && entry.Name() != storageAliasName {
			return resourceFailure("current_native_data_preserved")
		}
	}
	if existing, err := boundedRead(filepath.Join(target, storageAliasName), maxManifestBytes); err == nil {
		if !bytes.Equal(existing, raw) {
			return resourceFailure("home_storage_alias_identity_conflict")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return resourceCause("home_storage_alias_unavailable", err)
	} else if err := m.publishHomeMetadata(ctx, metadata, storageAliasName, raw); err != nil {
		return err
	}
	m.logAdoption(current, old.affinity.HomeID, "aliased", "")
	return nil
}
