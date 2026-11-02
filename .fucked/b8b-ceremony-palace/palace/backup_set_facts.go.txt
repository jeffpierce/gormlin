package palace

// backup_set_facts.go — reads a backup set's facts from the set's own
// directory. List, verify, restore and the repair gate all go through here, so
// every set that exists on disk appears, whichever build made it. The set is
// verified as it is read: VerifyOK is the outcome of reading it now, not a
// stored claim.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// backupMaxSets bounds how many set directories one list reads. Reaching it is
// a refusal that names the bound, never a silently shorter list.
const backupMaxSets = 1024

const backupSetStampLayout = "20060102T150405.000000000Z"

// backupSetIDs lists the set directories under backups/, newest first. The
// set id starts with its capture time, so name order is time order.
func (s *Store) backupSetIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, backupDirName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	if len(ids) > backupMaxSets {
		return nil, fmt.Errorf("palace: %d backup sets exceed the %d-set bound", len(ids), backupMaxSets)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids, nil
}

// backupSetNames returns the database names a set holds, read from the
// manifest (or, for a set without one, from its artifact file names) without
// decoding or verifying anything. A manifest that does not decode names none.
func (s *Store) backupSetNames(setID string) (names []string, found bool, err error) {
	if setID == "" || filepath.Base(setID) != setID || setID == "." || setID == ".." {
		return nil, false, nil
	}
	dir := s.backupSetDir(setID)
	info, statErr := os.Stat(dir)
	if os.IsNotExist(statErr) {
		return nil, false, nil
	}
	if statErr != nil {
		return nil, false, statErr
	}
	if !info.IsDir() {
		return nil, false, nil
	}
	raw, readErr := os.ReadFile(filepath.Join(dir, backupV2ManifestName))
	if os.IsNotExist(readErr) {
		return legacyArtifactNames(dir), true, nil
	}
	if readErr != nil {
		return nil, true, nil
	}
	manifest, decodeErr := decodeBackupV2Manifest(raw)
	if decodeErr != nil {
		return nil, true, nil
	}
	for _, row := range manifest.Databases {
		names = append(names, row.Database)
	}
	sort.Strings(names)
	return names, true, nil
}

// legacyArtifactNames names the databases of a set that has no manifest: each
// <database>.gob file except the catalog.
func legacyArtifactNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".gob") || name == "_gormlin-meta.gob" {
			continue
		}
		if database := strings.TrimSuffix(name, ".gob"); validName(database) {
			names = append(names, database)
		}
	}
	sort.Strings(names)
	return names
}

// backupSetBySetID reads and verifies one set; found is false when no
// directory is named that.
func (s *Store) backupSetBySetID(setID string) (backupReceipt, bool, error) {
	names, found, err := s.backupSetNames(setID)
	if err != nil || !found {
		return backupReceipt{}, false, err
	}
	return s.deriveBackupSet(setID, names), true, nil
}

// backupSetAll reads and verifies every set, newest first.
func (s *Store) backupSetAll() ([]backupReceipt, error) {
	ids, err := s.backupSetIDs()
	if err != nil {
		return nil, err
	}
	out := make([]backupReceipt, 0, len(ids))
	for _, id := range ids {
		receipt, found, err := s.backupSetBySetID(id)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, receipt)
		}
	}
	return out, nil
}

// backupSetByCommand finds the newest set made under a command id. The set id
// ends with a hash of the command id, which narrows the candidates; the
// manifest's own command id (when it carries one) must then agree.
func (s *Store) backupSetByCommand(commandID string) (backupReceipt, bool, error) {
	ids, err := s.backupSetIDs()
	if err != nil {
		return backupReceipt{}, false, err
	}
	suffix := "-" + backupCommandHash(commandID)
	for _, id := range ids {
		if !strings.HasSuffix(id, suffix) {
			continue
		}
		receipt, found, err := s.backupSetBySetID(id)
		if err != nil {
			return backupReceipt{}, false, err
		}
		if found && (receipt.CommandID == "" || receipt.CommandID == commandID) {
			return receipt, true, nil
		}
	}
	return backupReceipt{}, false, nil
}

// deriveBackupSet builds a set's facts from its directory. A set that cannot be
// read whole is still returned, named, with VerifyOK false and the cause.
func (s *Store) deriveBackupSet(setID string, names []string) backupReceipt {
	dir := s.backupSetDir(setID)
	receipt := backupReceipt{Action: "backup", SetID: setID, SavedAt: backupSetSavedAt(setID, dir)}
	for _, name := range names {
		receipt.Databases = append(receipt.Databases, backupDatabaseResult{Database: name})
	}
	manifestRaw, err := os.ReadFile(filepath.Join(dir, backupV2ManifestName))
	if err == nil {
		return deriveV2Set(receipt, dir, manifestRaw)
	}
	if !os.IsNotExist(err) {
		receipt.FormatVersion = backupV2FormatVersion
		receipt.VerifyCause = causeOf(backupUnreadableError("the Palace backup manifest is unreadable"))
		return receipt
	}
	return deriveLegacySet(receipt, dir, names)
}

func deriveV2Set(receipt backupReceipt, dir string, manifestRaw []byte) backupReceipt {
	receipt.FormatVersion, receipt.ManifestDigest = backupV2FormatVersion, backupV2Digest(manifestRaw)
	manifest, sets, snaps, raws, err := readVerifiedV2Set(dir)
	if err != nil {
		receipt.VerifyCause = causeOf(err)
		return receipt
	}
	receipt.CommandID = manifest.CommandID
	receipt.Databases = backupV2DatabaseResults(manifest, sets, snaps)
	receipt.Artifacts = backupV2ArtifactRecords(manifest)
	receipt.ByteDigest, receipt.StructureDigest, receipt.Counts = setLevelDigests(raws, snaps)
	receipt.VerifyOK = true
	return receipt
}

// deriveLegacySet reads a set made before manifests: <database>.gob files and
// a catalog, nothing else.
func deriveLegacySet(receipt backupReceipt, dir string, names []string) backupReceipt {
	receipt.FormatVersion = 1
	if len(names) == 0 {
		receipt.VerifyCause = causeOf(backupUndecodableError())
		return receipt
	}
	snaps, raws, err := readSetArtifacts(dir, names)
	if err != nil {
		receipt.VerifyCause = causeOf(err)
		return receipt
	}
	receipt.Databases = receipt.Databases[:0]
	for _, name := range names {
		receipt.Databases = append(receipt.Databases, backupDatabaseResult{Database: name,
			GraphRevision: snaps[name].GraphRevision, GenerationDigest: journalGenerationDigest(raws[name], nil)})
		receipt.Artifacts = append(receipt.Artifacts, backupArtifactRecord{Database: name, FileName: name + ".gob",
			Bytes: int64(len(raws[name])), SHA256: backupV2Digest(raws[name])})
	}
	receipt.ByteDigest, receipt.StructureDigest, receipt.Counts = setLevelDigests(raws, snaps)
	receipt.VerifyOK = true
	return receipt
}

// backupSetSavedAt is the capture time the set id begins with; a set whose id
// is not in that form reports its directory's modification time.
func backupSetSavedAt(setID, dir string) string {
	if len(setID) >= len(backupSetStampLayout) {
		if at, err := time.Parse(backupSetStampLayout, setID[:len(backupSetStampLayout)]); err == nil {
			return at.UTC().Format(time.RFC3339Nano)
		}
	}
	if info, err := os.Stat(dir); err == nil {
		return info.ModTime().UTC().Format(time.RFC3339Nano)
	}
	return ""
}

func backupNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }
