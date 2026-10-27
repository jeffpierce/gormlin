package config

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// settingsSection is the section of settings.json this package owns.
const settingsSection = "config"

// configReader is kept only so the exported ReadRevisionTx signature does not
// change under callers that still hold a query handle (wave C removes it).
type configReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func configError(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: cause}}
}

// BootstrapFileDigest records absence separately from a present empty file.
// No file contents or credentials are returned or logged.
func BootstrapFileDigest(dataRoot string) (string, error) {
	return bootstrapPathDigest(filepath.Join(dataRoot, "gormlin.json"))
}

func bootstrapPathDigest(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "absent", nil
	}
	if err != nil {
		return "", configError(seam.CodeConfigInvalid, "bootstrap_read_failed", "Cannot read the bootstrap configuration file.")
	}
	return digestBytes(data), nil
}

func digestBytes(data []byte) string {
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

// OpenAuthority opens the saved configuration from settings.json or seeds it
// exactly once. It never migrates or opens a database.
func OpenAuthority(ctx context.Context, l *ledger.Ledger, seed Config, log *slog.Logger) (*Authority, error) {
	return OpenAuthorityWithOptions(ctx, l, seed, InitialSeedOptions{}, log)
}

// OpenAuthorityWithOptions chooses the first provider graph when it seeds.
// l is only the carrier of the data root's homes while packages move off it.
func OpenAuthorityWithOptions(ctx context.Context, l *ledger.Ledger, seed Config, options InitialSeedOptions, log *slog.Logger) (*Authority, error) {
	if l == nil {
		return nil, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if log == nil {
		log = slog.Default()
	}
	if seed.BootstrapConfigPath == "" {
		seed.BootstrapConfigPath = filepath.Join(seed.DataRoot, "gormlin.json")
	}
	var err error
	if options.ProfileRelocation != nil {
		seed, _, err = rebaseProfileConfig(seed, options.ProfileRelocation)
		if err != nil {
			return nil, err
		}
	}
	digest, err := bootstrapPathDigest(seed.BootstrapConfigPath)
	if err != nil {
		return nil, err
	}
	seed.BootstrapInputDigest = digest
	settings := l.Homes().Settings
	var raw json.RawMessage
	found, err := settings.Read(settingsSection, &raw)
	if err != nil {
		return nil, err
	}
	snapshot := Snapshot{Revision: 1}
	migratedFace, state := "", "loaded"
	if !found {
		if options.FreshEmptyProviders && digest == "absent" {
			seed = freshEmptyProviderSeed(seed)
		}
		snapshot.Config, err = validateSnapshot(seed)
		if err != nil {
			return nil, err
		}
		state = "seeded"
	} else {
		snapshot.Config, migratedFace, err = decodeStoredConfig(raw)
		if err != nil {
			return nil, err
		}
	}
	changed := !found
	var upgraded bool
	snapshot, upgraded, err = upgradeNativeInstallations(snapshot)
	if err != nil {
		return nil, err
	}
	changed = changed || upgraded
	if options.ProfileRelocation != nil {
		var relocated bool
		snapshot, relocated, err = applyProfileRelocation(options.ProfileRelocation, snapshot)
		if err != nil {
			return nil, err
		}
		changed = changed || relocated
	}
	// A changed watched file or path is input to the live file layer, not a
	// reason to refuse the saved authority at startup.
	a := NewAuthority(snapshot.Config, log)
	a.ledger, a.revision = l, snapshot.Revision
	if changed {
		a.writeMu.Lock()
		err = a.persistLocked(snapshot.Config)
		a.writeMu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	if migratedFace != "" {
		a.log.Info("palace tool face migrated", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "face_id", migratedFace,
			"cause", "stored settings predate palace_tool_faces; the legacy palace_tool_face is now the one list entry and is written as the list at the next save")
	}
	a.startConsumers()
	activeAuthority.Store(a)
	a.log.Info("configuration opened", "module", "config", "receipt", true, "state", state, "revision", snapshot.Revision,
		"bootstrap_file_present", digest != "absent", "provider_origin", snapshot.Config.ProviderOrigin,
		"native_installations_upgraded", upgraded, "persisted", changed)
	return a, nil
}

// decodeStoredConfig reads one saved config section and migrates its face
// selection to the list (palace_tool_faces_migrate.go). The second result is
// the ID a legacy stored `palace_tool_face` became, or "" when nothing migrated.
func decodeStoredConfig(raw []byte) (Config, string, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, "", configError(seam.CodePolicyUnavailable, "snapshot_invalid", "The saved configuration cannot be read.")
	}
	migratedFace, err := migrateStoredPalaceToolFaces(raw, &cfg)
	if err != nil {
		return Config{}, "", configError(seam.CodePolicyUnavailable, "snapshot_invalid", "The saved configuration cannot be read.")
	}
	cfg, err = validateSnapshot(cfg)
	if err != nil {
		return Config{}, "", err
	}
	return cfg, migratedFace, nil
}

// persistLocked writes cfg to settings.json. The caller holds writeMu.
func (a *Authority) persistLocked(cfg Config) error {
	stored, err := configForStorage(cfg)
	if err != nil {
		return configError(seam.CodeConfigInvalid, "provider_state_persistence_hold", "Provider state uses a route descriptor that is not registered for durable configuration.")
	}
	if err := a.ledger.Homes().Settings.Write(settingsSection, stored); err != nil {
		a.log.Error("configuration persist failed", "module", "config", "revision", a.revision, "cause", err.Error())
		return err
	}
	return nil
}

// publishLocked saves next and makes it the live configuration. It replaces the
// ledger commit: either the file write succeeds and the in-process state moves
// to it, or nothing changes. The caller holds writeMu.
func (a *Authority) publishLocked(next Snapshot, source string) error {
	if err := a.persistLocked(next.Config); err != nil {
		return err
	}
	a.mu.Lock()
	previous := a.revision
	a.config, a.revision, a.source = cloneConfig(next.Config), next.Revision, source
	a.mu.Unlock()
	a.log.Info("configuration published", "module", "config", "previous_revision", previous,
		"revision", next.Revision, "source", source)
	return nil
}

// activeSnapshot is the live configuration, re-validated so time-dependent
// normalization (expired limit windows) is evaluated at read time.
func (a *Authority) activeSnapshot() (Snapshot, error) {
	a.mu.RLock()
	snapshot := a.snapshotLocked()
	a.mu.RUnlock()
	cfg, err := validateSnapshot(snapshot.Config)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Config = cfg
	return snapshot, nil
}

// revisionSnapshot returns the live configuration when revision is the live
// revision. Older revisions are not kept anywhere.
func (a *Authority) revisionSnapshot(revision uint64) (Snapshot, error) {
	if revision == 0 {
		return Snapshot{}, configError(seam.CodePolicyUnavailable, "revision_missing", "The accepted configuration revision is missing.")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return Snapshot{}, err
	}
	if snapshot.Revision != revision {
		a.log.Debug("configuration revision not live", "module", "config", "wanted_revision", revision, "live_revision", snapshot.Revision)
		return Snapshot{}, configError(seam.CodePolicyUnavailable, "revision_unavailable", "The accepted configuration revision is unavailable.")
	}
	return snapshot, nil
}
