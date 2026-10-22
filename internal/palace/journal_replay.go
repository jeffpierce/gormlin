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
	if snap.Name != "" && snap.Name != database {
		return nil, journalArtifactMeta{}, errors.New("palace: snapshot database identity mismatch")
	}
	ensureSnapshotMaps(snap)
	meta := journalArtifactMeta{Database: database, LineageID: snap.PersistenceLineageID,
		SnapshotDigest: digestBytes(snapshotRaw), SnapshotSequence: snap.AppliedWALSequence}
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
	if snap.AppliedWALSequence == h.BaseSequence && projectionDigest(snapshotRaw) != h.BaseSnapshotDigest {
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
	if frame.Action != "save" && frame.Action != "delete" {
		return fmt.Errorf("palace: unknown journal action %q", frame.Action)
	}
	if frame.Action == "save" {
		if frame.Memory.ID <= 0 {
			return errors.New("palace: journal save has invalid memory identity")
		}
		memory := detached(frame.Memory)
		snap.Memories[memory.ID] = &memory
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
		if frame.Receipt == nil {
			return errors.New("palace: memory operator journal frame lacks receipt")
		}
		if snap.MemoryReceipts == nil {
			snap.MemoryReceipts = map[string]memoryMutationReceipt{}
		}
		key := memoryReceiptKey(*frame.Receipt)
		if _, exists := snap.MemoryReceipts[key]; exists {
			return errors.New("palace: journal receipt already exists before replay")
		}
		snap.MemoryReceipts[key] = *frame.Receipt
		for _, evicted := range frame.EvictedReceipts {
			delete(snap.MemoryReceipts, evicted)
		}
	}
	snap.AppliedWALSequence = frame.Sequence
	return nil
}

func replayJournalFromStoreLocked(s *Store, database string, snap *snapshotData, snapshotRaw []byte) (*snapshotData, error) {
	path := journalPath(s.dir, database)
	walRaw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if snap.PersistenceLineageID == "" {
			return snap, nil
		}
		if snap.AppliedWALSequence != 0 {
			return nil, errors.New("palace: journal is missing behind a committed snapshot sequence")
		}
		h := journalHeader{Version: journalVersion, Database: database, LineageID: snap.PersistenceLineageID,
			BaseSnapshotDigest: projectionDigest(snapshotRaw), BaseSequence: snap.AppliedWALSequence}
		header, encodeErr := encodeJournalHeader(h)
		if encodeErr != nil {
			return nil, encodeErr
		}
		if err := atomicWriteSync(path, header); err != nil {
			return nil, err
		}
		return snap, nil
	}
	if err != nil {
		return nil, err
	}
	if snap.PersistenceLineageID == "" {
		return nil, errors.New("palace: legacy snapshot has an unexpected journal")
	}
	replayed, _, err := replayJournalArtifacts(snapshotRaw, walRaw, database)
	if err != nil {
		return nil, err
	}
	_, _, _, validEnd, err := parseJournal(walRaw)
	if err != nil {
		return nil, err
	}
	if validEnd < len(walRaw) {
		if err := os.Truncate(path, int64(validEnd)); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil {
			return nil, syncErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if err := syncStoreDir(filepath.Dir(path)); err != nil {
			return nil, err
		}
	}
	return replayed, nil
}
