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
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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

// OpenAuthority opens the existing canonical snapshot or seeds it exactly once.
// Migrations are owned by boot; this function never migrates or opens a ledger.
func OpenAuthority(ctx context.Context, l *ledger.Ledger, seed Config, log *slog.Logger) (*Authority, error) {
	return OpenAuthorityWithOptions(ctx, l, seed, InitialSeedOptions{}, log)
}

// OpenAuthorityWithOptions chooses the first provider graph inside the first-seed transaction.
func OpenAuthorityWithOptions(ctx context.Context, l *ledger.Ledger, seed Config, options InitialSeedOptions, log *slog.Logger) (*Authority, error) {
	if l == nil {
		return nil, configError(seam.CodePolicyUnavailable, "ledger_missing", "Durable configuration is unavailable.")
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
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var revision uint64
	var savedDigest string
	err = tx.QueryRow(ctx, `SELECT revision,bootstrap_file_digest FROM configuration_active WHERE singleton=1`).Scan(&revision, &savedDigest)
	if errors.Is(err, sql.ErrNoRows) {
		if options.FreshEmptyProviders && digest == "absent" {
			seed = freshEmptyProviderSeed(seed)
		}
		seed, err = validateSnapshot(seed)
		if err != nil {
			return nil, err
		}
		revision = 1
		if err = insertRevisionTx(ctx, tx, Snapshot{Config: seed, Revision: revision}); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO configuration_active(singleton,revision,bootstrap_file_digest) VALUES(1,?,?)`, revision, digest); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	snapshot, migratedFace, err := readRevisionMigrating(ctx, tx, revision)
	if err != nil {
		return nil, err
	}
	snapshot, err = upgradeNativeInstallationsTx(ctx, tx, snapshot)
	if err != nil {
		return nil, err
	}
	revision = snapshot.Revision
	if options.ProfileRelocation != nil {
		snapshot, _, err = applyProfileRelocationTx(ctx, tx, l.Path(), l.Identity(), options.ProfileRelocation, seed, snapshot)
		if err != nil {
			return nil, err
		}
		revision = snapshot.Revision
	}
	// A changed watched file or path is input to the live file layer, not a
	// reason to refuse the saved authority at startup.
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	a := NewAuthority(snapshot.Config, log)
	a.ledger, a.revision = l, snapshot.Revision
	if migratedFace != "" {
		a.log.Info("palace tool face migrated", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "face_id", migratedFace,
			"cause", "stored revision predates palace_tool_faces; the legacy palace_tool_face is now the one list entry and is written as the list at the next save")
	}
	a.startConsumers()
	a.log.Info("configuration opened", "module", "config", "receipt", true, "revision", revision, "bootstrap_file_present", digest != "absent", "provider_origin", snapshot.Config.ProviderOrigin)
	return a, nil
}

func insertRevisionTx(ctx context.Context, tx *ledger.WriteTx, snapshot Snapshot) error {
	if err := validateStandingDefinitionsTx(ctx, tx, snapshot.Config); err != nil {
		return err
	}
	stored, err := configForStorage(snapshot.Config)
	if err != nil {
		return configError(seam.CodeConfigInvalid, "provider_state_persistence_hold", "Provider state uses a route descriptor that is not registered for durable configuration.")
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO configuration_revisions(revision,snapshot_json,created_at) VALUES(?,?,?)`, snapshot.Revision, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func readRevision(ctx context.Context, q configReader, revision uint64) (Snapshot, error) {
	snapshot, _, err := readRevisionMigrating(ctx, q, revision)
	return snapshot, err
}

// readRevisionMigrating reads one stored revision and migrates its face selection
// to the list (palace_tool_faces_migrate.go). The second result is the ID a legacy
// stored `palace_tool_face` became, or "" when nothing migrated. Only the boot
// caller logs it; a later Read of the same legacy row migrates it again silently,
// until the next save writes the list.
func readRevisionMigrating(ctx context.Context, q configReader, revision uint64) (Snapshot, string, error) {
	var out Snapshot
	if revision == 0 {
		return out, "", configError(seam.CodePolicyUnavailable, "revision_missing", "The accepted configuration revision is missing.")
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT snapshot_json FROM configuration_revisions WHERE revision=?`, revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, "", configError(seam.CodePolicyUnavailable, "revision_unavailable", "The accepted configuration revision is unavailable.")
	}
	if err != nil {
		return out, "", err
	}
	if err = json.Unmarshal([]byte(raw), &out.Config); err != nil {
		return out, "", configError(seam.CodePolicyUnavailable, "snapshot_invalid", "The saved configuration snapshot cannot be read.")
	}
	migratedFace, err := migrateStoredPalaceToolFaces([]byte(raw), &out.Config)
	if err != nil {
		return out, "", configError(seam.CodePolicyUnavailable, "snapshot_invalid", "The saved configuration snapshot cannot be read.")
	}
	out.Config, err = validateSnapshot(out.Config)
	if err != nil {
		return Snapshot{}, "", err
	}
	out.Revision = revision
	return out, migratedFace, nil
}

// ReadRevisionTx uses only the caller's query snapshot. Both admission's read
// preflight and its authoritative writer qualify the same immutable revision.
func ReadRevisionTx(ctx context.Context, tx configReader, revision uint64) (Snapshot, error) {
	return readRevision(ctx, tx, revision)
}

// ReadRevision returns one immutable persisted configuration revision. It is
// for deriving accepted-operation resources; current settings must still be
// read through Read before admitting new work.
func (a *Authority) ReadRevision(ctx context.Context, revision uint64) (Snapshot, error) {
	if a.ledger == nil {
		current := a.Current()
		if current.Revision != revision {
			return Snapshot{}, configError(seam.CodePolicyUnavailable, "revision_unavailable", "The accepted configuration revision is unavailable.")
		}
		return current, nil
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Close()
	return readRevision(ctx, tx, revision)
}

func CheckRevisionTx(ctx context.Context, tx *ledger.WriteTx, revision uint64) error {
	var active uint64
	if err := tx.QueryRow(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&active); err != nil {
		return err
	}
	if revision == 0 || active != revision {
		return configError(seam.CodeConfigStale, "revision_changed", "Settings changed before this request was accepted. Refresh and send a new request.")
	}
	return nil
}

// Read always uses the ledger on production authorities. Current is a cache
// retained for legacy consumers; it must never authorize production admission.
func (a *Authority) Read(ctx context.Context) (Snapshot, error) {
	snapshot, err := a.readWithConsumerErrors(ctx)
	if onlyNonBlockingConsumerErrors(err) {
		err = nil
	}
	if err != nil {
		return snapshot, err
	}
	if err := a.projectPalaceProfiles(ctx, &snapshot); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func (a *Authority) readWithConsumerErrors(ctx context.Context) (Snapshot, error) {
	if a.ledger == nil {
		return a.Current(), nil
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Close()
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		return Snapshot{}, err
	}
	snapshot, err := readRevision(ctx, tx, revision)
	if err != nil {
		return Snapshot{}, err
	}
	var source sql.NullString
	if err = tx.QueryRow(ctx, `SELECT source FROM configuration_actions WHERE resulting_revision=? AND outcome='applied' ORDER BY created_at DESC LIMIT 1`, revision).Scan(&source); err == nil && source.Valid {
		snapshot.Source = source.String
	}
	tx.Close()
	if err := a.refreshConsumers(ctx, snapshot); err != nil {
		return snapshot, err
	}
	return snapshot, nil
}
