package palace

// journal_checkpoint.go — a whole-snapshot checkpoint and its journal reset,
// split out of journal_store.go for the 300-line limit. The snapshot is hashed
// while it streams to disk, so the journal header and the Generation token take
// that hash instead of reading the file back (gormlin_bugs:580: every
// checkpoint used to re-read the snapshot it had just written).

import (
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"
)

// countingHash is a SHA-256 that also counts the bytes it was given.
type countingHash struct {
	hash.Hash
	n int64
}

func (c *countingHash) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return c.Hash.Write(p)
}

// encodeSnapshotFile writes engine's encoding to path, flushed to disk, and
// returns the digests of exactly the bytes written. A failed write removes it.
func encodeSnapshotFile(path string, engine *snapshotData) (engineDigests, error) {
	f, err := os.Create(path)
	if err != nil {
		return engineDigests{}, err
	}
	sum := &countingHash{Hash: sha256.New()}
	writeErr := gob.NewEncoder(io.MultiWriter(f, sum)).Encode(engine)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return engineDigests{}, errors.Join(writeErr, removeCheckpointTemp(path)) // a temp left behind is named in the error
	}
	digests := engineDigests{snapshotBytes: sum.n}
	copy(digests.snapshotSum[:], sum.Sum(nil))
	return digests, nil
}

// renameSnapshot is a test seam for the on-lock temp -> <db>.gob rename; it must stay os.Rename in production.
var renameSnapshot = os.Rename

// writeSnapshotBytesLocked is writeSnapshotTempLocked for the first journal of
// a legacy database, which has no checkpoint trigger of its own.
func (s *Store) writeSnapshotBytesLocked(database string, engine *snapshotData) (engineDigests, error) {
	return s.writeSnapshotTempLocked(database, engine, "journal_first")
}

// writeSnapshotTempLocked replaces <db>.gob with engine's encoding and returns
// the digests of exactly the bytes written. The encoding goes to a temp of this
// attempt's own (checkpointTempPath), so a temp another process holds open
// after a failed attempt cannot block the next one. A temp that cannot be
// removed is one WARN (checkpointTempLeft) on top of the caller's failure ERROR.
func (s *Store) writeSnapshotTempLocked(database string, engine *snapshotData, trigger string) (engineDigests, error) {
	tmp := checkpointTempPath(s.dir, database, engine.AppliedWALSequence)
	digests, err := encodeSnapshotFile(tmp, engine)
	if err != nil {
		s.checkpointTempLeft(database, trigger, tmp, removeCheckpointTemp(tmp)) // encodeSnapshotFile removed it once; a temp still held is named here
		return engineDigests{}, err
	}
	if err := renameSnapshot(tmp, filepath.Join(s.dir, database+".gob")); err != nil {
		s.checkpointTempLeft(database, trigger, tmp, removeCheckpointTemp(tmp))
		return engineDigests{}, err
	}
	if err := syncStoreDir(s.dir); err != nil {
		return digests, &checkpointOutcomeError{cause: err, outcome: "snapshot replaced but directory sync failed"}
	}
	return digests, nil
}

// resetJournalLocked rewrites the journal as a bare header based on the
// snapshot whose SHA-256 is snapshotDigest, and returns the header's bytes.
func (s *Store) resetJournalLocked(database string, engine *snapshotData, snapshotDigest string) ([]byte, error) {
	h := journalHeader{Version: journalVersion, Database: database, LineageID: engine.PersistenceLineageID,
		BaseSnapshotDigest: snapshotDigest, BaseSequence: engine.AppliedWALSequence}
	raw, err := encodeJournalHeader(h)
	if err != nil {
		return nil, err
	}
	return raw, atomicWriteSync(journalPath(s.dir, database), raw)
}

// checkpointJournalLocked persists engine whole, under the Store lock, and
// publishes it; trigger names why (checkpoint INFO). Any error drops the
// engine (markJournalUncertain), so the next access reloads what is actually
// on disk; nothing unpersisted is ever published.
func (s *Store) checkpointJournalLocked(database string, engine *snapshotData, trigger string) (err error) {
	started := time.Now()
	walBefore := fileBytes(journalPath(s.dir, database))
	left := "the old snapshot and the whole journal, still valid"
	defer func() {
		if err != nil {
			s.checkpointFailed(database, trigger, false, err, left)
			s.markJournalUncertain(database, err)
		}
	}()
	if err := s.prepareCheckpointSequenceLocked(database, engine); err != nil {
		return err
	}
	digests, err := s.writeSnapshotTempLocked(database, engine, trigger)
	if outcome := (*checkpointOutcomeError)(nil); errors.As(err, &outcome) {
		left = "the new snapshot (directory sync unconfirmed) and the old journal, whose frames up to it are skipped on replay"
	}
	if err != nil {
		return err
	}
	encoded := time.Since(started)
	left = "the new snapshot and the old journal, whose frames up to it are skipped by sequence on replay"
	header, err := s.resetJournalLocked(database, engine, digests.snapshotDigest())
	if err != nil {
		return &checkpointOutcomeError{cause: err, outcome: "snapshot committed but journal reset uncertain"}
	}
	s.recordWrittenLocked(database, engine, digests, header)
	s.checkpointCommitted(checkpointReceipt{database: database, trigger: trigger, sequence: engine.AppliedWALSequence,
		walBytes: walBefore, walBytesAfter: int64(len(header)), snapshotBytes: digests.snapshotBytes,
		encode: encoded, lockHold: time.Since(started)})
	s.databaseWritten(database)
	return nil
}

// recordWrittenLocked publishes engine, just persisted whole, with the record
// of the files the Store wrote. A file that cannot be stat'd right after the
// write leaves the engine unpublished, and the next access reloads it.
func (s *Store) recordWrittenLocked(database string, engine *snapshotData, digests engineDigests, journal []byte) {
	files, err := statEngineFiles(s.dir, database)
	if err == nil {
		err = digests.setJournal(journal, files.journal != nil)
	}
	if err != nil {
		s.forgetEngineLocked(database, "record_failed")
		if s.log != nil {
			s.log.Warn("palace engine not recorded after its write; the next access reloads it", "module", "palace",
				"operation", "engine_record", "database", database, "error", err)
		}
		return
	}
	s.publishLocked(database, newPublishedEngine(engine, files, digests))
}

// recordFromDiskLocked publishes engine, just written by a path that does not
// carry its digests (a legacy database's first journal), by hashing the files
// once. It costs one read of the database and is logged as such.
func (s *Store) recordFromDiskLocked(database string, engine *snapshotData, cause string) {
	raw, err := os.ReadFile(filepath.Join(s.dir, database+".gob"))
	journal, journalErr := readOptionalRegularBytes(journalPath(s.dir, database))
	if err == nil {
		err = journalErr
	}
	if err != nil {
		s.forgetEngineLocked(database, "record_failed")
		if s.log != nil {
			s.log.Warn("palace engine not recorded after its write; the next access reloads it", "module", "palace",
				"operation", "engine_record", "database", database, "cause", cause, "error", err)
		}
		return
	}
	digests := engineDigests{snapshotBytes: int64(len(raw)), snapshotSum: sha256.Sum256(raw)}
	s.recordWrittenLocked(database, engine, digests, journal)
	if s.log != nil {
		s.log.Info("palace engine recorded from disk", "module", "palace", "operation", "engine_record", "database", database,
			"cause", cause, "snapshot_bytes", len(raw), "journal_bytes", len(journal))
	}
}
