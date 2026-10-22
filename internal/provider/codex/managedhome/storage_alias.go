package managedhome

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"io"
	"os"
	"path/filepath"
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
	physical := filepath.Join(m.root, alias.Storage.HomeID)
	if err := checkedHomeMove(m.root, currentPath, physical); err != nil {
		return "", seam.NativeHomeAffinity{}, err
	}
	return physical, alias.Storage, nil
}

// Caller holds the exact v1 lock and the account metadata lock. Older actors
// still discover and acquire that very same physical v1 lock pathname.
func (m *Manager) aliasLegacy(current seam.NativeHomeAffinity, old legacyHome) error {
	target := filepath.Join(m.root, current.HomeID)
	if err := checkedHomeMove(m.root, target, old.path); err != nil {
		return err
	}
	created := false
	if err := os.Mkdir(target, 0700); err == nil {
		created = true
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := secureDirectory(target, false); err != nil {
		return err
	}
	lock, err := openExclusive(filepath.Join(target, lockName))
	if err != nil {
		return err
	}
	defer lock.Close()
	metadata := &Home{manager: m, affinity: current, manifestAffinity: current, path: target}
	if err := metadata.checkManifest(created); err != nil {
		return err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != manifestName && entry.Name() != lockName && entry.Name() != storageAliasName {
			return resourceFailure("current_native_data_preserved")
		}
	}
	if created {
		if err := atomicWrite(filepath.Join(target, manifestName), manifestBytes(current), false); err != nil {
			return err
		}
	}
	alias := storageAlias{1, current.HomeID, old.affinity}
	raw, err := json.Marshal(alias)
	if err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(target, storageAliasName), raw, true); err != nil {
		return err
	}
	m.logAdoption(current, old.affinity.HomeID, "aliased", "")
	return nil
}
