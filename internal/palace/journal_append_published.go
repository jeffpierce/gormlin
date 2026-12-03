package palace

// journal_append_published.go — appending a journal frame to a database whose
// published record still matches its files (gormlin_bugs:580 cost 1).
//
// While the record matches, the journal on disk is exactly the one the Store
// last wrote or loaded: its header was validated at load, it has no torn tail
// (an append that might have left one drops the engine, markJournalUncertain),
// and its highest sequence is the published engine's AppliedWALSequence. So an
// append writes just the new frame and extends the recorded journal digest,
// instead of reading and parsing the whole journal again. Anything else (no
// record, a legacy journal-less database, files that moved) takes the full
// path in journal_store.go.

import (
	"errors"
	"fmt"
	"os"
)

// appendablePublishedLocked returns database's published record when engine is
// its published engine and its files still match the record, or nil.
func (s *Store) appendablePublishedLocked(database string, engine *snapshotData) *publishedEngine {
	p := s.published[database]
	if p == nil || p.snap != engine || s.engines[database] != engine || p.files.journal == nil ||
		engine.PersistenceLineageID == "" || !p.digests.journal {
		return nil
	}
	files, err := statEngineFiles(s.dir, database)
	if err != nil || p.files.changed(files) != "" {
		return nil
	}
	return p
}

func (s *Store) appendPublishedJournalLocked(database string, p *publishedEngine, candidate *snapshotData, frame journalFrame) error {
	engine := p.snap
	if engine.AppliedWALSequence == ^uint64(0) {
		return errors.New("palace: journal sequence exhausted")
	}
	frame.Sequence, frame.Database = engine.AppliedWALSequence+1, database
	frame.NextID, frame.GraphRevision = candidate.NextID, candidate.GraphRevision
	frame.Memory = detached(frame.Memory)
	appended, err := appendJournalFrame(nil, frame)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(journalPath(s.dir, database), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	written, injected := appended, error(nil)
	if s.ckpt.appendFault != nil {
		if cut := s.ckpt.appendFault(database, frame.Action, appended); cut != nil {
			written, injected = cut, errors.New("palace: injected journal append fault")
		}
	}
	writeErr := writeAll(f, written)
	if writeErr == nil {
		writeErr = injected
	}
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
	digests := p.digests
	files, err := statEngineFiles(s.dir, database)
	if err == nil {
		err = digests.extendJournal(appended)
	}
	if err != nil {
		// The frame is durable; only the record is missing, so the next
		// access reloads (and replays this frame) instead of trusting it.
		s.forgetEngineLocked(database, "record_failed")
		if s.log != nil {
			s.log.Warn("palace engine not recorded after its journal append; the next access reloads it", "module", "palace",
				"operation", "engine_record", "database", database, "sequence", frame.Sequence, "error", err)
		}
	} else {
		next := newPublishedEngine(candidate, files, digests)
		next.chain, next.stateFrames = p.chain, p.stateFrames
		if isStateFrame(frame.Action) {
			next.stateFrames++
		}
		s.publishLocked(database, next)
	}
	s.journalDiagnostic("append", database, frame, len(appended), "committed", "")
	s.databaseWritten(database)
	s.maybeCheckpointLocked(database)
	return nil
}
