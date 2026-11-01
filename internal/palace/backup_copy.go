package palace

// backup_copy.go — the byte-copy helpers for the "Backup" section of
// contracts/catalog/palace-backup.v1.md. The streaming per-database copy and
// the catalog read were removed as unreachable; the artifact write and the
// set-id helpers remain.
//
// W-native, not ported: palace-backup.v1.md states no file in this
// subsystem is a port (see backup_structure.go for the one named exception).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"time"
)

// backupMaxArtifactBytes is the per-artifact bound ruling 53 keeps.
const backupMaxArtifactBytes = 512 << 20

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

func backupSetID(now time.Time, commandID string) string {
	return now.UTC().Format(backupSetStampLayout) + "-" + backupCommandHash(commandID)
}

// backupCommandHash is the part of a set id that names the command it was made
// under.
func backupCommandHash(commandID string) string {
	sum := sha256.Sum256([]byte(commandID))
	return hex.EncodeToString(sum[:4])
}
