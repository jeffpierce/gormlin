package palace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func replayJournalArtifacts(snapshotRaw, walRaw []byte, database string) (*snapshotData, journalArtifactMeta, error) {
	snap, err := decodeSnapshotBytes(snapshotRaw)
	if err != nil {
		return nil, journalArtifactMeta{}, err
	}
	return replayJournalOnto(snap, digestBytes(snapshotRaw), walRaw, database)
}

// replayJournalOnto applies walRaw's frames to snap, a private copy decoded
// from the snapshot whose SHA-256 is snapshotDigest, so a loader that already
// decoded the snapshot never decodes or hashes it a second time.
func replayJournalOnto(snap *snapshotData, snapshotDigest string, walRaw []byte, database string) (*snapshotData, journalArtifactMeta, error) {
	if snap.Name != "" && snap.Name != database {
		return nil, journalArtifactMeta{}, errors.New("palace: snapshot database identity mismatch")
	}
	ensureSnapshotMaps(snap)
	meta := journalArtifactMeta{Database: database, LineageID: snap.PersistenceLineageID,
		SnapshotDigest: snapshotDigest, SnapshotSequence: snap.AppliedWALSequence}
	if len(walRaw) == 0 {
		if snap.PersistenceLineageID != "" {
			return nil, meta, errors.New("palace: journal is missing for lineaged snapshot")
		}
		return snap, meta, nil
	}
	h, frames, highest, _, err := parseJournal(walRaw)
	if err != nil {
		return nil, meta, err
	}
	if snap.PersistenceLineageID == "" || h.Database != database || h.LineageID != snap.PersistenceLineageID {
		return nil, meta, errors.New("palace: journal lineage or database mismatch")
	}
	if snap.AppliedWALSequence < h.BaseSequence {
		return nil, meta, errors.New("palace: snapshot predates journal base")
	}
	if snap.AppliedWALSequence == h.BaseSequence && snapshotDigest != h.BaseSnapshotDigest {
		return nil, meta, errors.New("palace: journal base snapshot digest mismatch")
	}
	for _, frame := range frames {
		if frame.Sequence > snap.AppliedWALSequence {
			if err := applyJournalFrame(snap, frame); err != nil {
				return nil, meta, err
			}
		}
	}
	if highest > snap.AppliedWALSequence {
		snap.AppliedWALSequence = highest
	}
	meta.LineageID, meta.WALBaseSequence, meta.WALHighestSequence = h.LineageID, h.BaseSequence, highest
	meta.WALDigest = digestBytes(walRaw)
	return snap, meta, nil
}

func applyJournalFrame(snap *snapshotData, frame journalFrame) error {
	if isStateFrame(frame.Action) {
		if frame.Action == frameKindGraph && (frame.Delta == nil || frame.Delta.Edges == nil) {
			return errors.New("palace: graph frame has no edge delta")
		}
		if err := applyStateDelta(snap, frame.Delta); err != nil {
			return err
		}
		if frame.NextID > 0 {
			snap.NextID = frame.NextID
		}
		snap.GraphRevision = frame.GraphRevision
		snap.AppliedWALSequence = frame.Sequence
		return nil
	}
	if frame.Action != "save" && frame.Action != "delete" {
		return fmt.Errorf("palace: unknown journal action %q", frame.Action)
	}
	if frame.Action == "save" {
		if frame.Memory.ID <= 0 {
			return errors.New("palace: journal save has invalid memory identity")
		}
		memory := detached(frame.Memory)
		snap.Memories[memory.ID] = &memory
		if frame.CitationEdges != nil {
			replaceCitationEdges(snap, *frame.CitationEdges)
		}
	} else {
		if snap.Memories[frame.Memory.ID] == nil {
			return errors.New("palace: journal delete targets an absent memory")
		}
		deleteMemoryEdges(snap, frame.Memory.ID)
		delete(snap.Memories, frame.Memory.ID)
	}
	if frame.NextID > 0 {
		snap.NextID = frame.NextID
	}
	snap.GraphRevision = frame.GraphRevision
	if frame.MemoryOperator {
		if frame.Action == "save" && frame.AutoEmbed != nil {
			snap.AutoEmbeds[frame.Memory.ID] = *frame.AutoEmbed
		} else {
			delete(snap.AutoEmbeds, frame.Memory.ID)
		}
	}
	snap.AppliedWALSequence = frame.Sequence
	return nil
}

// replayJournalFromStoreLocked replays database's journal onto snap, decoded
// from the snapshot whose SHA-256 is snapshotDigest. It returns the journal's
// bytes as they are on disk afterwards (nil when there is no journal file),
// whether it wrote the journal (a created header, a cut torn tail or a reset)
// and how many state frames the journal holds.
func replayJournalFromStoreLocked(s *Store, database string, snap *snapshotData, snapshotDigest string) (*snapshotData, []byte, bool, int, error) {
	path := journalPath(s.dir, database)
	walRaw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if snap.PersistenceLineageID == "" {
			return snap, nil, false, 0, nil
		}
		if snap.AppliedWALSequence != 0 {
			return nil, nil, false, 0, errors.New("palace: journal is missing behind a committed snapshot sequence")
		}
		h := journalHeader{Version: journalVersion, Database: database, LineageID: snap.PersistenceLineageID,
			BaseSnapshotDigest: snapshotDigest, BaseSequence: snap.AppliedWALSequence}
		header, encodeErr := encodeJournalHeader(h)
		if encodeErr != nil {
			return nil, nil, false, 0, encodeErr
		}
		if err := atomicWriteSync(path, header); err != nil {
			return nil, nil, false, 0, err
		}
		return snap, header, true, 0, nil
	}
	if err != nil {
		return nil, nil, false, 0, err
	}
	if snap.PersistenceLineageID == "" {
		return nil, nil, false, 0, errors.New("palace: legacy snapshot has an unexpected journal")
	}
	replayed, _, err := replayJournalOnto(snap, snapshotDigest, walRaw, database)
	if err != nil {
		return nil, nil, false, 0, err
	}
	_, frames, highest, validEnd, err := parseJournal(walRaw)
	if err != nil {
		return nil, nil, false, 0, err
	}
	stateFrames := countStateFrames(frames)
	wrote := false
	if validEnd < len(walRaw) {
		if err := truncateJournalSync(path, validEnd); err != nil {
			return nil, nil, false, 0, err
		}
		walRaw, wrote = walRaw[:validEnd], true
	}
	// A whole-state checkpoint landed but its journal reset did not. Rebase
	// only after validating/replaying the old pair, so the next append is usable.
	if highest < replayed.AppliedWALSequence {
		header, err := s.resetJournalLocked(database, replayed, snapshotDigest)
		if err != nil {
			return nil, nil, false, 0, err
		}
		walRaw, wrote, stateFrames = header, true, 0
	}
	return replayed, walRaw, wrote, stateFrames, nil
}

// countStateFrames counts the state frames (journal_state_frames.go) in frames.
func countStateFrames(frames []journalFrame) int {
	n := 0
	for _, frame := range frames {
		if isStateFrame(frame.Action) {
			n++
		}
	}
	return n
}

func truncateJournalSync(path string, validEnd int) error {
	if err := os.Truncate(path, int64(validEnd)); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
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
	return syncStoreDir(filepath.Dir(path))
}
