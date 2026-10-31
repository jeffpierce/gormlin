package palace

// backup_copy.go — the streaming, never-re-encoding copy the "Backup"
// section of contracts/catalog/palace-backup.v1.md requires, plus the Store
// read that hands it the exact bytes a stamped Generation names.
//
// W-native, not ported: palace-backup.v1.md states no file in this
// subsystem is a port (see backup_structure.go for the one named exception).
// backupReadCurrent is additive on *Store, written here rather than in
// projection_source.go, and calls only that file's own already-exported and
// already-private helpers (readPublishedBytesLocked, decodePublishedLocked,
// generationLocked, projectionDigest) — it changes nothing about how a
// Generation is computed, it only also hands the raw bytes that computation
// already read, so a backup never has to read the file twice under the lock.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// backupMaxArtifactBytes is the per-artifact bound ruling 53 keeps.
const backupMaxArtifactBytes = 512 << 20

// backupMaxAttempts is the re-acquire limit ruling 53 keeps: a mismatch
// between the copy's digest and the stamped Generation means a mutation
// renamed a new file under the read, so the read-and-copy is retried before
// refusing backup_generation_moved.
const backupMaxAttempts = 3

// backupReadCurrent reads one database's current durable bytes and its
// stamped Generation in one lock hold, so the copy that follows is
// guaranteed to match the digest this call reports. It decodes only when the
// digest is new, exactly as CurrentGeneration (projection_source.go) does;
// this is that same logic, additionally handing back the raw bytes it already
// read, so a backup never has to reopen the file to get them.
func (s *Store) backupReadCurrent(ctx context.Context, database string) ([]byte, Generation, error) {
	if err := s.projectionPreflight(ctx, database); err != nil {
		return nil, Generation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readPublishedBytesLocked(database)
	if err != nil {
		return nil, Generation{}, err
	}
	digest := projectionDigest(raw)
	if previous, ok := s.generations[database]; ok && previous.Digest == digest {
		return raw, previous, nil
	}
	snap, err := s.decodePublishedLocked(database, raw)
	if err != nil {
		return nil, Generation{}, err
	}
	return raw, s.generationLocked(database, digest, snap.GraphRevision), nil
}

// backupReadCatalog reads the catalog file's exact durable bytes under the
// Store's own lock. The catalog is copied into every set (palace-backup
// "State ownership"), never re-encoded, alongside the named databases.
func (s *Store) backupReadCatalog() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return os.ReadFile(filepath.Join(s.dir, "_gormlin-meta.gob"))
}

// backupArtifactCopy is one artifact written into a set directory: its raw
// bytes were streamed to disk while a SHA-256 was computed over them, and the
// bytes are decoded once more here so the caller gets counts and a
// structural render without a second file read.
type backupArtifactCopy struct {
	fileName string
	bytes    int64
	digest   string
	raw      []byte
	snap     *snapshotData // nil for the catalog artifact
}

// writeArtifactBytes streams raw to dst computing its SHA-256 while it
// writes — a single pass, never a second encode — refusing before writing
// past the per-artifact bound.
func writeArtifactBytes(dst string, raw []byte) (string, error) {
	if int64(len(raw)) > backupMaxArtifactBytes {
		return "", backupBoundError()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, hash), bytes.NewReader(raw))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return "", closeErr
	}
	return hexEncode(hash.Sum(nil)), nil
}

// backupOneDatabase copies one database's current durable bytes into
// setDir/<database>.gob, retrying up to backupMaxAttempts times if a
// concurrent mutation renamed the file underneath the read. expected, when
// non-empty, is the caller's optional expected_generation and is honoured
// first: a mismatch refuses without copying.
func (s *Store) backupOneDatabase(ctx context.Context, database, setDir, expected string) (backupArtifactCopy, Generation, error) {
	var last error
	for attempt := 1; attempt <= backupMaxAttempts; attempt++ {
		raw, gen, err := s.backupReadCurrent(ctx, database)
		if err != nil {
			return backupArtifactCopy{}, Generation{}, backupUnavailableError(err)
		}
		if expected != "" && expected != gen.Digest {
			return backupArtifactCopy{}, Generation{}, backupGenerationExpectedError()
		}
		dst := filepath.Join(setDir, database+".gob")
		digest, err := writeArtifactBytes(dst, raw)
		if err != nil {
			return backupArtifactCopy{}, Generation{}, err
		}
		if digest != gen.Digest {
			last = fmt.Errorf("palace: backup %q: copy digest moved under the read (attempt %d)", database, attempt)
			continue
		}
		snap, err := decodeSnapshotBytes(raw)
		if err != nil {
			return backupArtifactCopy{}, Generation{}, backupUndecodableError()
		}
		if snap.Name != "" && snap.Name != database {
			return backupArtifactCopy{}, Generation{}, backupIdentityError()
		}
		ensureSnapshotMaps(snap)
		return backupArtifactCopy{fileName: database + ".gob", bytes: int64(len(raw)), digest: digest, raw: raw, snap: snap}, gen, nil
	}
	_ = last
	return backupArtifactCopy{}, Generation{}, backupGenerationMovedError()
}

func backupSetID(now time.Time, commandID string) string {
	return now.UTC().Format(backupSetStampLayout) + "-" + backupCommandHash(commandID)
}

// backupCommandHash is the part of a set id that names the command it was made
// under.
func backupCommandHash(commandID string) string {
	sum := sha256.Sum256([]byte(commandID))
	return hex.EncodeToString(sum[:4])
}
