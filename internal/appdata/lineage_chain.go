package appdata

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func sourceProfileRelocationRoots(source, ledgerRelative string, backup *ledger.BackupManifest) ([]string, error) {
	roots := []string{source}
	if backup == nil {
		return roots, nil
	}
	marker := filepath.Join(source, lineageFilename)
	info, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return roots, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > lineageMaxBytes {
		return roots, nil
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return nil, err
	}
	var saved profileLineage
	if json.Unmarshal(data, &saved) != nil || saved.Version != 1 || saved.CopyID == "" || saved.Backup.IntegrityCheck != "ok" ||
		saved.Backup.LedgerIdentity != backup.LedgerIdentity || !samePath(saved.TargetRoot, source) ||
		filepath.ToSlash(filepath.Clean(saved.TargetLedgerRelative)) != ledgerRelative ||
		filepath.ToSlash(filepath.Clean(saved.SourceLedgerRelative)) != ledgerRelative {
		return roots, nil
	}
	chain := saved.RelocationRoots
	if len(chain) == 0 {
		chain = []string{saved.SourceRoot, saved.TargetRoot}
	}
	if len(chain) == 0 || !samePath(chain[len(chain)-1], source) {
		return roots, nil
	}
	for _, root := range chain {
		if !filepath.IsAbs(root) {
			return roots, nil
		}
	}
	return uniqueRoots(chain), nil
}

func uniqueRoots(input []string) []string {
	result := make([]string, 0, len(input))
	for _, root := range input {
		found := false
		for _, existing := range result {
			if samePath(existing, root) {
				found = true
				break
			}
		}
		if !found {
			result = append(result, filepath.Clean(root))
		}
	}
	return result
}
