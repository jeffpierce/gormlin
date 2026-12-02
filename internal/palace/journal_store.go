package palace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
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
// hit the ambiguity is reported with its cause; nothing is latched. cause is
// that error, carried onto this WARN too (walframes_review FOUND a).
func (s *Store) markJournalUncertain(database string, cause error) {
	s.forgetEngineLocked(database, "journal_uncertain")
	s.databaseWritten(database)
	if s.log != nil {
		attrs := []any{"module", "palace.journal", "database", database}
		if cause != nil {
			attrs = append(attrs, "cause", cause.Error())
		}
		s.log.Warn("palace journal outcome uncertain; engine dropped and reloaded from disk on next access", attrs...)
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
			err := errors.New("palace: journal missing behind loaded snapshot; reopen required")
			s.markJournalUncertain(database, err)
			return nil, journalHeader{}, err
		}
		if engine.AppliedWALSequence == 0 && s.engines[database] == engine {
			if _, err := s.writeSnapshotBytesLocked(database, engine); err != nil {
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
			s.markJournalUncertain(database, err)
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
	if p := s.appendablePublishedLocked(database, engine); p != nil {
		return s.appendPublishedJournalLocked(database, p, candidate, frame)
	}
	if engine.PersistenceLineageID == "" {
		// A legacy journal-less database gets its lineage on its first
		// append. The lineage goes on a copy: the published engine is never
		// written, and the copy stands in for it until the append publishes.
		lineaged := *engine
		engine = &lineaged
		s.engines[database] = engine
	}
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
		err := errors.New("palace: journal sequence differs from loaded state; reopen required")
		s.markJournalUncertain(database, err)
		return err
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
		s.markJournalUncertain(database, writeErr)
		return fmt.Errorf("palace: journal append outcome uncertain: %w", writeErr)
	}
	candidate.PersistenceLineageID = engine.PersistenceLineageID
	candidate.AppliedWALSequence = frame.Sequence
	s.engines[database] = candidate
	s.recordFromDiskLocked(database, candidate, "journal_slow_path")
	if p := s.published[database]; p != nil && p.snap == candidate {
		p.stateFrames = countStateFrames(append(frames, frame))
	}
	s.journalDiagnostic("append", database, frame, len(newRaw)-len(raw), "committed", "")
	s.databaseWritten(database)
	s.maybeCheckpointLocked(database)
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

// atomicTempSeams is nil outside tests: remove, a hook between close and rename, log.
type atomicTempSeams struct {
	remove      func(string) error
	afterClosed func(string)
	log         *slog.Logger
}

var atomicSeams atomic.Pointer[atomicTempSeams]

// atomicWriteSync replaces path (always a <db>.gob.wal journal) with raw via a
// temp of its own, <path>.<16 hex>.tmp (main.gob.wal.9f2c41d07a3b5e68.tmp): on
// Windows another process can hold a temp open without delete sharing, and a
// fixed name made that leftover fail every later rename, and so Close. A temp
// that cannot be removed is a WARN and is never reused. A crash before the
// rename leaves one too: Open's cleanup and Backup's skip must match
// *.gob.wal.*.tmp (the old fixed name was <db>.gob.wal.tmp).
func atomicWriteSync(path string, raw []byte) error {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp, seams := path+"."+hex.EncodeToString(nonce[:])+".tmp", atomicSeams.Load()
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
		removeAtomicTemp(path, tmp, writeErr)
		return writeErr
	}
	if seams != nil && seams.afterClosed != nil {
		seams.afterClosed(tmp)
	}
	if err := os.Rename(tmp, path); err != nil {
		removeAtomicTemp(path, tmp, err)
		return err
	}
	return syncStoreDir(filepath.Dir(path))
}

// removeAtomicTemp removes the temp of a write that failed with cause; a temp
// already gone is fine, any other failure is one WARN with the real error. The
// logger is slog.Default (the app log): atomicWriteSync has no Store.
func removeAtomicTemp(path, tmp string, cause error) {
	remove, log := os.Remove, slog.Default()
	if seams := atomicSeams.Load(); seams != nil {
		if seams.remove != nil {
			remove = seams.remove
		}
		if seams.log != nil {
			log = seams.log
		}
	}
	if err := remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("palace journal temp file not removed", "module", "palace.journal", "operation", "atomic_write",
			"database", strings.TrimSuffix(filepath.Base(path), ".gob.wal"), "path", tmp, "error", err, "write_error", cause,
			"effect", "left on disk; later journal writes use temp names of their own and are not blocked by it")
	}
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
