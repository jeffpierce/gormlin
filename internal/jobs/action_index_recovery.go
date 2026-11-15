package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// repairActionIndex preserves the unreadable index before replacing it with a
// record independently established by the retained journal or job anchor.
// The caller holds the jobfiles placement lock.
func repairActionIndex(dir string, record actionJournalRecord, cause error) error {
	path := actionIndexPath(dir, record.Action.Receipt.CommandID)
	if _, err := os.Stat(actionRecoveredIndexPath(dir, record.Action.Receipt.CommandID)); err == nil {
		return fmt.Errorf("recovered action index is itself unavailable: %w", cause)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return writeActionIndex(dir, record)
	}
	if err != nil {
		return fmt.Errorf("preserve damaged action index: %w", err)
	}
	defer source.Close()
	damageDir := filepath.Join(dir, "index-damage")
	if err = os.MkdirAll(damageDir, 0o700); err != nil {
		return err
	}
	copyFile, err := os.CreateTemp(damageDir, ".index-*.tmp")
	if err != nil {
		return err
	}
	copyName := copyFile.Name()
	defer os.Remove(copyName)
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(copyFile, hash), io.LimitReader(source, filestore.MaxLineBytes+1))
	if err == nil && n > filestore.MaxLineBytes {
		err = fmt.Errorf("damaged action index exceeds preservation bound")
	}
	if err == nil {
		err = copyFile.Sync()
	}
	if closeErr := copyFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("preserve damaged action index: %w", err)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	dest := filepath.Join(damageDir, "index-"+digest+".json")
	if existing, openErr := os.Open(dest); openErr == nil {
		existingHash := sha256.New()
		existingSize, copyErr := io.Copy(existingHash, io.LimitReader(existing, filestore.MaxLineBytes+1))
		err = copyErr
		if closeErr := existing.Close(); err == nil {
			err = closeErr
		}
		if err != nil || existingSize > filestore.MaxLineBytes || hex.EncodeToString(existingHash.Sum(nil)) != digest {
			return fmt.Errorf("retained damaged action index differs")
		}
	} else if !errors.Is(openErr, os.ErrNotExist) {
		return openErr
	} else if err = os.Rename(copyName, dest); err != nil {
		return err
	}
	syncActionDir(damageDir)
	if err = source.Close(); err != nil {
		return err
	}
	if err = writeActionIndex(dir, record); err != nil {
		return fmt.Errorf("repair action index after preserving evidence (%v): %w", cause, err)
	}
	return nil
}
