package palace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

func journalPath(dir, database string) string { return filepath.Join(dir, database+".gob.wal") }

func rejectOrphanJournal(dir, database string) error {
	if _, err := os.Lstat(journalPath(dir, database)); err == nil {
		return errors.New("palace: journal exists without its snapshot")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func newLineageID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (s *Store) ensureJournalLineageLocked(database string, engine *snapshotData) error {
	if engine.PersistenceLineageID != "" {
		return nil
	}
	lineage, err := newLineageID()
	if err != nil {
		return err
	}
	engine.PersistenceLineageID = lineage
	engine.AppliedWALSequence = 0
	return nil
}

// markJournalUncertain is called where a journal write may or may not have
// reached disk. It drops the loaded engine so the next access to the database
// reloads snapshot and journal from disk through the same replay used at open:
// a frame that landed is applied, a torn tail is truncated, and the database
// stays writable. The caller still returns its own error, so the one write that
// hit the ambiguity is reported with its cause; nothing is latched.
func (s *Store) markJournalUncertain(database string) {
	delete(s.engines, database)
	s.databaseWritten(database)
	if s.log != nil {
		s.log.Warn("palace journal outcome uncertain; engine dropped and reloaded from disk on next access",
			"module", "palace.journal", "database", database)
	}
}

func (s *Store) ensureJournalReadyLocked(database string, engine *snapshotData) ([]byte, journalHeader, error) {
	if err := s.ensureJournalLineageLocked(database, engine); err != nil {
		return nil, journalHeader{}, err
	}
	walPath := journalPath(s.dir, database)
	raw, err := os.ReadFile(walPath)
	if errors.Is(err, os.ErrNotExist) {
		snapshotRaw, readErr := os.ReadFile(filepath.Join(s.dir, database+".gob"))
		if readErr != nil {
			return nil, journalHeader{}, readErr
		}
		diskSnapshot, decodeErr := decodeSnapshotBytes(snapshotRaw)
		if decodeErr != nil {
			return nil, journalHeader{}, decodeErr
		}
		if diskSnapshot.AppliedWALSequence != engine.AppliedWALSequence {
			s.markJournalUncertain(database)
			return nil, journalHeader{}, errors.New("palace: journal missing behind loaded snapshot; reopen required")
		}
		if engine.AppliedWALSequence == 0 && s.engines[database] == engine {
			if err := s.writeSnapshotBytesLocked(database, engine); err != nil {
				return nil, journalHeader{}, err
			}
			snapshotRaw, readErr = os.ReadFile(filepath.Join(s.dir, database+".gob"))
			if readErr != nil {
				return nil, journalHeader{}, readErr
			}
		}
		h := journalHeader{Version: journalVersion, Database: database, LineageID: engine.PersistenceLineageID,
			BaseSnapshotDigest: projectionDigest(snapshotRaw), BaseSequence: engine.AppliedWALSequence}
		raw, err = encodeJournalHeader(h)
		if err != nil {
			return nil, h, err
		}
		if err := atomicWriteSync(walPath, raw); err != nil {
			s.markJournalUncertain(database)
			return nil, h, err
		}
		return raw, h, nil
	}
	if err != nil {
		return nil, journalHeader{}, err
	}
	h, _, err := decodeJournalHeader(raw)
	if err != nil {
		return nil, h, err
	}
	if h.Database != database || h.LineageID != engine.PersistenceLineageID || h.BaseSequence > engine.AppliedWALSequence {
		return nil, h, errors.New("palace: journal base identity does not match snapshot")
	}
	return raw, h, nil
}

func (s *Store) appendMemoryJournalLocked(database string, engine, candidate *snapshotData, frame journalFrame) error {
	raw, header, err := s.ensureJournalReadyLocked(database, engine)
	if err != nil {
		return err
	}
	_, frames, highest, validEnd, err := parseJournal(raw)
	if err != nil {
		return err
	}
	if validEnd != len(raw) {
		if err := os.Truncate(journalPath(s.dir, database), int64(validEnd)); err != nil {
			return err
		}
		f, err := os.OpenFile(journalPath(s.dir, database), os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		raw = raw[:validEnd]
	}
	if highest != engine.AppliedWALSequence || (len(frames) == 0 && header.BaseSequence != highest) {
		s.markJournalUncertain(database)
		return errors.New("palace: journal sequence differs from loaded state; reopen required")
	}
	if highest == ^uint64(0) {
		return errors.New("palace: journal sequence exhausted")
	}
	frame.Sequence, frame.Database = highest+1, database
	frame.NextID, frame.GraphRevision = candidate.NextID, candidate.GraphRevision
	frame.Memory = detached(frame.Memory)
	newRaw, err := appendJournalFrame(raw, frame)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(journalPath(s.dir, database), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	writeErr := writeAll(f, newRaw[len(raw):])
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		s.markJournalUncertain(database)
		return fmt.Errorf("palace: journal append outcome uncertain: %w", writeErr)
	}
	candidate.PersistenceLineageID = engine.PersistenceLineageID
	candidate.AppliedWALSequence = frame.Sequence
	s.engines[database] = candidate
	s.journalDiagnostic("append", database, frame, len(newRaw)-len(raw), "committed", "")
	s.databaseWritten(database)
	return nil
}

func writeAll(w io.Writer, raw []byte) error {
	for len(raw) > 0 {
		n, err := w.Write(raw)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		raw = raw[n:]
	}
	return nil
}

func atomicWriteSync(path string, raw []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	writeErr := writeAll(f, raw)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncStoreDir(filepath.Dir(path))
}

func syncStoreDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func digestBytes(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

func (s *Store) writeSnapshotBytesLocked(database string, engine *snapshotData) error {
	tmp := filepath.Join(s.dir, database+".gob.tmp")
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	writeErr := gobEncodeSync(f, engine)
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, database+".gob")); err != nil {
		return err
	}
	if err := syncStoreDir(s.dir); err != nil {
		return &checkpointOutcomeError{cause: err, outcome: "snapshot replaced but directory sync failed"}
	}
	return nil
}

func (s *Store) resetJournalLocked(database string, engine *snapshotData, snapshotPath string) error {
	snapshotRaw, err := os.ReadFile(snapshotPath)
	if err != nil {
		return err
	}
	h := journalHeader{Version: journalVersion, Database: database, LineageID: engine.PersistenceLineageID,
		BaseSnapshotDigest: projectionDigest(snapshotRaw), BaseSequence: engine.AppliedWALSequence}
	raw, err := encodeJournalHeader(h)
	if err != nil {
		return err
	}
	return atomicWriteSync(journalPath(s.dir, database), raw)
}

func (s *Store) checkpointJournalLocked(database string, engine *snapshotData) (err error) {
	defer func() {
		if err != nil {
			s.markJournalUncertain(database)
		}
	}()
	if err := s.prepareCheckpointSequenceLocked(database, engine); err != nil {
		return err
	}
	if err := s.writeSnapshotBytesLocked(database, engine); err != nil {
		return err
	}
	if err := s.resetJournalLocked(database, engine, filepath.Join(s.dir, database+".gob")); err != nil {
		return &checkpointOutcomeError{cause: err, outcome: "snapshot committed but journal reset uncertain"}
	}
	s.journalCheckpointDiagnostic(database, journalFrame{Sequence: engine.AppliedWALSequence})
	s.databaseWritten(database)
	return nil
}
