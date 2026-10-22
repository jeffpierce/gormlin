package palace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// backupCaptureJournaled captures every named database pair and the catalog at
// one Store-lock instant. It never converts or checkpoints legacy snapshots.
func (s *Store) backupCaptureJournaled(ctx context.Context, databases []string) ([]journalArtifactSet, []byte, error) {
	if s == nil {
		return nil, nil, errors.New("palace: store unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, nil, err
	}
	if len(databases) == 0 || len(databases) > 64 {
		return nil, nil, errors.New("palace: backup database count is invalid")
	}
	seen := make(map[string]struct{}, len(databases))
	for _, database := range databases {
		if !validName(database) {
			return nil, nil, errors.New("palace: invalid backup database name")
		}
		if _, exists := seen[database]; exists {
			return nil, nil, errors.New("palace: duplicate backup database")
		}
		seen[database] = struct{}{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := memoryContext(ctx); err != nil {
		return nil, nil, err
	}
	sets := make([]journalArtifactSet, 0, len(databases))
	for _, database := range databases {
		if _, exists := s.catalog[database]; !exists {
			return nil, nil, fmt.Errorf("palace: database %q is not catalogued", database)
		}
		snapshotRaw, err := readRegularBytes(filepath.Join(s.dir, database+".gob"))
		if err != nil {
			return nil, nil, err
		}
		walRaw, err := readOptionalRegularBytes(journalPath(s.dir, database))
		if err != nil {
			return nil, nil, err
		}
		if len(snapshotRaw) > backupMaxArtifactBytes || len(walRaw) > backupMaxArtifactBytes {
			return nil, nil, backupBoundError()
		}
		snap, meta, err := replayJournalArtifacts(snapshotRaw, walRaw, database)
		if err != nil {
			return nil, nil, err
		}
		digest := journalGenerationDigest(snapshotRaw, walRaw)
		generation := s.generationLocked(database, digest, snap.GraphRevision)
		sets = append(sets, journalArtifactSet{Database: database, SnapshotRaw: snapshotRaw, WALRaw: walRaw,
			Snapshot: snap, Meta: meta, Generation: generation})
	}
	catalogRaw, err := readRegularBytes(filepath.Join(s.dir, "_gormlin-meta.gob"))
	if err != nil {
		return nil, nil, err
	}
	if len(catalogRaw) > backupMaxArtifactBytes {
		return nil, nil, backupBoundError()
	}
	return sets, catalogRaw, nil
}

func readRegularBytes(path string) ([]byte, error) {
	return readBoundedRegularBytes(path, false)
}

func readOptionalRegularBytes(path string) ([]byte, error) {
	return readBoundedRegularBytes(path, true)
}

func readBoundedRegularBytes(path string, optional bool) ([]byte, error) {
	f, err := os.Open(path)
	if optional && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		if optional {
			return nil, errors.New("palace: journal is not a regular file")
		}
		return nil, errors.New("palace: artifact is not a regular file")
	}
	if info.Size() > backupMaxArtifactBytes {
		return nil, backupBoundError()
	}
	raw, err := io.ReadAll(io.LimitReader(f, backupMaxArtifactBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > backupMaxArtifactBytes {
		return nil, backupBoundError()
	}
	return raw, nil
}

// materializeJournalSnapshotOffline writes a normal snapshot into a new target
// and leaves both supplied source artifacts untouched. Callers must enforce
// that the source Store is offline before presenting this as a rollback.
func materializeJournalSnapshotOffline(snapshotRaw, walRaw []byte, database, destination string) (journalArtifactMeta, error) {
	snap, meta, err := replayJournalArtifacts(snapshotRaw, walRaw, database)
	if err != nil {
		return meta, err
	}
	if destination == "" || !filepath.IsAbs(destination) {
		return meta, errors.New("palace: rollback destination must be absolute")
	}
	if _, err := os.Lstat(destination); err == nil {
		return meta, errors.New("palace: rollback destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return meta, err
	}
	snap.PersistenceLineageID = ""
	snap.AppliedWALSequence = 0
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return meta, err
	}
	tmp := destination + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return meta, err
	}
	encodeErr := gobEncodeSync(f, snap)
	closeErr := f.Close()
	if encodeErr == nil {
		encodeErr = closeErr
	}
	if encodeErr != nil {
		_ = os.Remove(tmp)
		return meta, encodeErr
	}
	if err := os.Rename(tmp, destination); err != nil {
		_ = os.Remove(tmp)
		return meta, err
	}
	if err := syncStoreDir(filepath.Dir(destination)); err != nil {
		return meta, err
	}
	return meta, nil
}
