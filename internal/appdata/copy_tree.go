package appdata

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

const profileLedgerRelativePath = "ledger/gormlin-ledger.db"

type treeManifest struct {
	FileCount    int64
	ByteCount    int64
	TreeSHA256   string
	LedgerBackup *ledger.BackupManifest
}

type treeEntry struct {
	path string
	info os.FileInfo
}

func copyTree(ctx context.Context, source, stage string, rootMode os.FileMode, selectedLedger string) (treeManifest, error) {
	var result treeManifest
	var entries []treeEntry
	sourceIdentity, err := canonicalProfilePath(source)
	if err != nil {
		return result, fmt.Errorf("appdata: resolve source identity: %w", err)
	}
	ledgerPath := filepath.Join(sourceIdentity, filepath.FromSlash(profileLedgerRelativePath))
	if selectedLedger != "" {
		ledgerPath, err = canonicalProfilePath(selectedLedger)
		if err != nil {
			return result, fmt.Errorf("appdata: resolve selected source ledger: %w", err)
		}
		if !isWithin(sourceIdentity, ledgerPath) {
			return result, errors.New("appdata: selected source ledger is outside the explicit source root")
		}
	}
	ledgerRelative, err := filepath.Rel(sourceIdentity, ledgerPath)
	if err != nil {
		return result, fmt.Errorf("appdata: resolve selected source ledger: %w", err)
	}
	ledgerRelative = filepath.Clean(ledgerRelative)
	ledgerInfo, ledgerErr := os.Lstat(ledgerPath)
	hasLedger := ledgerErr == nil
	if ledgerErr != nil && !errors.Is(ledgerErr, os.ErrNotExist) {
		return result, fmt.Errorf("appdata: inspect profile ledger: %w", ledgerErr)
	}
	if hasLedger && !ledgerInfo.Mode().IsRegular() {
		return result, errors.New("appdata: profile ledger is not a regular file")
	}
	err = filepath.WalkDir(sourceIdentity, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("appdata: enumerate source tree: %w", walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// WalkDir receives sourceIdentity, so derive every destination from that
		// same namespace. Mixing the caller's alias spelling with canonical walk
		// paths can produce ../private/... and stage outside this copy tree.
		rel, err := filepath.Rel(sourceIdentity, path)
		if err != nil {
			return fmt.Errorf("appdata: resolve source entry: %w", err)
		}
		if rel == "." {
			return nil
		}
		if hasLedger && isLedgerSidecar(rel, ledgerRelative) {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("appdata: inspect source entry: %w", err)
		}
		destination, err := stagedEntryPath(stage, rel)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.Mkdir(destination, 0o700); err != nil {
				return fmt.Errorf("appdata: stage directory: %w", err)
			}
			entries = append(entries, treeEntry{path: destination, info: info})
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return fmt.Errorf("appdata: read source link: %w", err)
			}
			if err := os.Symlink(link, destination); err != nil {
				return fmt.Errorf("appdata: stage source link: %w", err)
			}
			entries = append(entries, treeEntry{path: destination, info: info})
			result.FileCount++
			result.ByteCount += int64(len(link))
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("appdata: unsupported profile entry type at %q", rel)
		}
		if hasLedger && filepath.Clean(rel) == ledgerRelative {
			manifest, err := ledger.BackupExistingReadOnly(ctx, path, destination)
			if err != nil {
				return fmt.Errorf("appdata: snapshot profile ledger: %w", err)
			}
			if err := os.Chmod(destination, info.Mode().Perm()); err != nil {
				return fmt.Errorf("appdata: preserve ledger mode: %w", err)
			}
			_ = os.Remove(destination + ".manifest.json")
			copy := manifest
			result.LedgerBackup = &copy
			result.FileCount++
			result.ByteCount += manifest.ByteCount
			entries = append(entries, treeEntry{path: destination, info: info})
			return nil
		}
		bytes, err := copyRegular(ctx, path, destination, info)
		if err != nil {
			return err
		}
		result.FileCount++
		result.ByteCount += bytes
		entries = append(entries, treeEntry{path: destination, info: info})
		return nil
	})
	if err != nil {
		return result, err
	}
	result.TreeSHA256, err = hashTree(stage, entries, rootMode)
	if err != nil {
		return result, err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].info.IsDir() {
			if err := os.Chmod(entries[i].path, entries[i].info.Mode().Perm()); err != nil {
				return result, fmt.Errorf("appdata: preserve directory mode: %w", err)
			}
		}
	}
	if err := os.Chmod(stage, rootMode.Perm()); err != nil {
		return result, fmt.Errorf("appdata: preserve profile root mode: %w", err)
	}
	return result, nil
}

func stagedEntryPath(stage, rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) || rel == "." {
		return "", errors.New("appdata: source entry has an invalid staging path")
	}
	destination := filepath.Join(stage, rel)
	within, err := filepath.Rel(stage, destination)
	if err != nil || within == ".." || filepath.IsAbs(within) || len(within) > 3 && within[:3] == ".."+string(filepath.Separator) {
		return "", errors.New("appdata: source entry escapes the staging directory")
	}
	return destination, nil
}

func isLedgerSidecar(rel, ledgerRelative string) bool {
	name := filepath.Clean(rel)
	ledger := filepath.Clean(ledgerRelative)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if name == ledger+suffix {
			return true
		}
	}
	return false
}

func copyRegular(ctx context.Context, source, destination string, before os.FileInfo) (int64, error) {
	in, err := os.Open(source)
	if err != nil {
		return 0, fmt.Errorf("appdata: open source file: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, before.Mode().Perm())
	if err != nil {
		return 0, fmt.Errorf("appdata: create staged file: %w", err)
	}
	sourceDigest := sha256.New()
	count, copyErr := copyWithContext(ctx, out, io.TeeReader(in, sourceDigest))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return 0, errors.Join(copyErr, closeErr)
	}
	after, err := os.Stat(source)
	if err != nil {
		return 0, fmt.Errorf("appdata: verify source file: %w", err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
		return 0, errors.New("appdata: profile file changed while it was copied")
	}
	stagedDigest := sha256.New()
	staged, err := os.Open(destination)
	if err != nil {
		return 0, fmt.Errorf("appdata: reopen staged file for verification: %w", err)
	}
	_, digestErr := io.Copy(stagedDigest, staged)
	closeErr = staged.Close()
	if digestErr != nil || closeErr != nil {
		return 0, errors.Join(digestErr, closeErr)
	}
	if !equalDigest(sourceDigest.Sum(nil), stagedDigest.Sum(nil)) {
		return 0, errors.New("appdata: staged file content did not verify")
	}
	if err := os.Chmod(destination, before.Mode().Perm()); err != nil {
		return 0, fmt.Errorf("appdata: preserve file mode: %w", err)
	}
	return count, nil
}

func equalDigest(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, 128*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}
