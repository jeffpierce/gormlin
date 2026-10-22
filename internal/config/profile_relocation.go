package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProfileRelocation is supplied only after appdata.Adopt proves that the
// selected source profile was copied into the selected target root.
type ProfileRelocation struct {
	OwnerIdentity   string
	SourceRoot      string
	TargetRoot      string
	AdoptionReceipt appdata.Receipt
}

func relocationRoots(value *ProfileRelocation) ([]string, string, error) {
	if value == nil || value.OwnerIdentity == "" || value.SourceRoot == "" || value.TargetRoot == "" {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_owner_missing", "The copied profile relocation owner is incomplete.")
	}
	source, err := filepath.Abs(filepath.Clean(value.SourceRoot))
	if err != nil {
		return nil, "", err
	}
	target, err := filepath.Abs(filepath.Clean(value.TargetRoot))
	if err != nil {
		return nil, "", err
	}
	if sameConfigPath(source, target) || configPathWithin(source, target) || configPathWithin(target, source) {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_overlap", "The copied profile source and target must be separate roots.")
	}
	receiptSource, err := filepath.Abs(filepath.Clean(value.AdoptionReceipt.SourceRoot))
	if err != nil {
		return nil, "", err
	}
	receiptTarget, err := filepath.Abs(filepath.Clean(value.AdoptionReceipt.TargetRoot))
	if err != nil {
		return nil, "", err
	}
	backup := value.AdoptionReceipt.LedgerBackup
	if !sameConfigPath(receiptSource, source) || !sameConfigPath(receiptTarget, target) ||
		(value.AdoptionReceipt.Outcome != "copied" && value.AdoptionReceipt.Outcome != "recovered_interrupted_target" && value.AdoptionReceipt.Outcome != "recovered_published_copy") ||
		value.AdoptionReceipt.CopyID == "" ||
		backup == nil || backup.LedgerIdentity == "" || backup.IntegrityCheck != "ok" {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_copy_unproven", "The copied profile ledger could not be verified for relocation.")
	}
	roots := value.AdoptionReceipt.RelocationRoots
	if len(roots) == 0 {
		roots = []string{source}
	}
	foundSource := false
	clean := make([]string, 0, len(roots))
	for _, root := range roots {
		absolute, pathErr := filepath.Abs(filepath.Clean(root))
		if pathErr != nil || !filepath.IsAbs(root) {
			return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_invalid", "The verified copied profile roots are malformed.")
		}
		if sameConfigPath(absolute, source) {
			foundSource = true
		}
		duplicate := false
		for _, existing := range clean {
			if sameConfigPath(existing, absolute) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			clean = append(clean, absolute)
		}
	}
	if !foundSource {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_invalid", "The verified copied profile roots are incomplete.")
	}
	return clean, target, nil
}

func relocateOwnedPath(path string, sources []string, target string) (string, bool, error) {
	if path == "" {
		return path, false, nil
	}
	clean, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", false, err
	}
	var matched string
	for _, source := range sources {
		if sameConfigPath(clean, source) || configPathWithin(source, clean) {
			if len(source) > len(matched) {
				matched = source
			}
		}
	}
	if matched == "" {
		return path, false, nil
	}
	rel, err := filepath.Rel(matched, clean)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path, false, nil
	}
	return filepath.Join(target, rel), true, nil
}

func rebaseProfileConfig(cfg Config, relocation *ProfileRelocation) (Config, bool, error) {
	sources, target, err := relocationRoots(relocation)
	if err != nil {
		return Config{}, false, err
	}
	changed := false
	paths := []*string{&cfg.BootstrapConfigPath, &cfg.DataRoot, &cfg.LedgerPath, &cfg.ShellUDF, &cfg.MemoryDatabaseDirectory}
	for _, path := range paths {
		updated, didChange, err := relocateOwnedPath(*path, sources, target)
		if err != nil {
			return Config{}, false, err
		}
		if didChange {
			*path, changed = updated, true
		}
	}
	return cfg, changed, nil
}

// RelocateProfilePaths returns a copy of seed with Gormlin-owned paths beneath
// the selected source profile rebased beneath its verified adopted target.
// The seed itself is not modified, and operator-owned paths remain unchanged.
func RelocateProfilePaths(seed Config, relocation *ProfileRelocation) (Config, error) {
	relocated, _, err := rebaseProfileConfig(seed, relocation)
	return relocated, err
}

func sameConfigPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func configPathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func applyProfileRelocationTx(ctx context.Context, tx *ledger.WriteTx, openedLedgerPath, openedLedgerIdentity string, relocation *ProfileRelocation, seed Config, snapshot Snapshot) (Snapshot, bool, error) {
	if relocation == nil {
		return snapshot, false, nil
	}
	old := snapshot.Config
	updated, changed, err := rebaseProfileConfig(old, relocation)
	if err != nil {
		return Snapshot{}, false, err
	}
	seeded, _, err := rebaseProfileConfig(seed, relocation)
	if err != nil {
		return Snapshot{}, false, err
	}
	backupIdentity := relocation.AdoptionReceipt.LedgerBackup.LedgerIdentity
	if openedLedgerIdentity != backupIdentity {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "profile_relocation_ledger_identity_mismatch", "The opened ledger is not the verified copied profile ledger.")
	}
	if !sameConfigPath(updated.BootstrapConfigPath, seeded.BootstrapConfigPath) ||
		!sameConfigPath(updated.LedgerPath, seeded.LedgerPath) ||
		!sameConfigPath(filepath.Clean(openedLedgerPath), filepath.Clean(seeded.LedgerPath)) {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "profile_relocation_identity_mismatch", "The selected profile does not match the opened configuration ledger.")
	}
	if !changed {
		return Snapshot{Config: updated, Revision: snapshot.Revision}, false, nil
	}
	if updated.BootstrapConfigPath == old.BootstrapConfigPath {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "profile_relocation_bootstrap_unmapped", "The selected profile bootstrap path is outside its source root.")
	}
	if snapshot.Revision >= uint64(^uint64(0)>>1) {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "revision_exhausted", "The settings revision cannot advance.")
	}
	updated, err = validateSnapshot(updated)
	if err != nil {
		return Snapshot{}, false, err
	}
	next := Snapshot{Config: updated, Revision: snapshot.Revision + 1}
	if err := insertRevisionTx(ctx, tx, next); err != nil {
		return Snapshot{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE configuration_active SET revision=? WHERE singleton=1 AND revision=?`, next.Revision, snapshot.Revision); err != nil {
		return Snapshot{}, false, err
	}
	if err := recordProfileRelocation(ctx, tx, relocation, snapshot.Revision, next.Revision); err != nil {
		return Snapshot{}, false, err
	}
	return next, true, nil
}

func recordProfileRelocation(ctx context.Context, tx *ledger.WriteTx, relocation *ProfileRelocation, previous, next uint64) error {
	sources, target, err := relocationRoots(relocation)
	if err != nil {
		return err
	}
	metadata := struct {
		Owner, Target, CopyID string
		Sources               []string
	}{relocation.OwnerIdentity, target, relocation.AdoptionReceipt.CopyID, sources}
	endpoint, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	requestHash := sha256.Sum256(endpoint)
	digest := hex.EncodeToString(requestHash[:])
	commandHash := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%v\x00%s\x00%s\x00%d", metadata.Owner, metadata.Sources, metadata.Target, metadata.CopyID, previous)))
	commandID := "profile-relocation-" + hex.EncodeToString(commandHash[:12])
	receiptID := seam.NewOpaqueID()
	result := next
	receipt := seam.ConfigApplyReceipt{CommandID: seam.OpaqueID(commandID), ReceiptID: receiptID, ExpectedRevision: previous,
		ObservedRevision: previous, ResultingRevision: &result, Outcome: "applied",
		Message: "Profile data paths were relocated to the selected application root.", CreatedAt: time.Now().UTC(), ConsumerErrors: []string{}}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO configuration_actions(command_id,request_digest,source,endpoint_json,expected_revision,observed_revision,resulting_revision,outcome,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		commandID, digest, "appdata.relocation", string(endpoint), fmt.Sprint(previous), previous, next, "applied", receiptID, string(raw), receipt.CreatedAt.Format(time.RFC3339Nano))
	return err
}
