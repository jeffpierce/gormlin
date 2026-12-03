package palace

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
)

// Version 2 adds a checksummed frame-length header. Version 1 was never shipped
// against a user Palace corpus, so this is an implementation boundary change.
const journalVersion uint16 = 2

var journalMagic = []byte("GORMWAL2")

type journalHeader struct {
	Version                                 uint16
	Database, LineageID, BaseSnapshotDigest string
	BaseSequence                            uint64
}

type journalFrame struct {
	Sequence         uint64
	Database, Action string
	Memory           Memory
	NextID           int64
	GraphRevision    uint64
	AutoEmbed        *autoEmbedJob
	MemoryOperator   bool
	// CommandID is the caller-supplied id of the memory command, for log
	// correlation only; nothing reads it back.
	CommandID string
	// CitationEdges replaces the memory's stored citation out-edges in the same
	// frame as the memory write (citation_edges_plan.go); nil leaves them.
	CitationEdges *citationEdgeFrame
	// Delta is a state frame's change (journal_state_frames.go): Action is
	// embed, auto_embed, index_run or graph. nil on save and delete frames.
	Delta *stateDelta
}

type journalArtifactMeta struct {
	Database, LineageID                                   string
	SnapshotDigest, WALDigest                             string
	SnapshotSequence, WALBaseSequence, WALHighestSequence uint64
}

func encodeJournalHeader(h journalHeader) ([]byte, error) {
	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(h); err != nil {
		return nil, err
	}
	if payload.Len() > 1<<20 {
		return nil, errors.New("palace: journal header exceeds bound")
	}
	out := append([]byte(nil), journalMagic...)
	out = binary.BigEndian.AppendUint32(out, uint32(payload.Len()))
	out = append(out, payload.Bytes()...)
	sum := sha256.Sum256(payload.Bytes())
	return append(out, sum[:]...), nil
}

func decodeJournalHeader(raw []byte) (journalHeader, int, error) {
	var h journalHeader
	if len(raw) < len(journalMagic)+4 || !bytes.Equal(raw[:len(journalMagic)], journalMagic) {
		return h, 0, errors.New("palace: journal header magic is invalid")
	}
	pos := len(journalMagic)
	n := int(binary.BigEndian.Uint32(raw[pos : pos+4]))
	pos += 4
	if n < 1 || n > 1<<20 || len(raw) < pos+n+sha256.Size {
		return h, 0, io.ErrUnexpectedEOF
	}
	payload := raw[pos : pos+n]
	pos += n
	want := sha256.Sum256(payload)
	if !bytes.Equal(want[:], raw[pos:pos+sha256.Size]) {
		return h, 0, errors.New("palace: journal header checksum mismatch")
	}
	pos += sha256.Size
	dec := gob.NewDecoder(bytes.NewReader(payload))
	if err := dec.Decode(&h); err != nil {
		return h, 0, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return h, 0, errors.New("palace: journal header has trailing gob data")
	}
	if h.Version != journalVersion || h.Database == "" || h.LineageID == "" {
		return h, 0, errors.New("palace: journal header identity is invalid")
	}
	return h, pos, nil
}

func appendJournalFrame(raw []byte, frame journalFrame) ([]byte, error) {
	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(frame); err != nil {
		return nil, err
	}
	if payload.Len() > 64<<20 {
		return nil, errors.New("palace: journal frame exceeds bound")
	}
	out := append([]byte(nil), raw...)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(payload.Len()))
	out = append(out, length[:]...)
	lengthDigest := sha256.Sum256(length[:])
	out = append(out, lengthDigest[:]...)
	out = append(out, payload.Bytes()...)
	sum := sha256.Sum256(payload.Bytes())
	return append(out, sum[:]...), nil
}

func parseJournal(raw []byte) (journalHeader, []journalFrame, uint64, int, error) {
	h, pos, err := decodeJournalHeader(raw)
	if err != nil {
		return h, nil, 0, 0, err
	}
	frames := make([]journalFrame, 0)
	if h.BaseSequence == ^uint64(0) && pos < len(raw) {
		return h, nil, 0, 0, errors.New("palace: journal sequence overflow")
	}
	next := h.BaseSequence + 1
	for pos < len(raw) {
		start := pos
		if len(raw)-pos < 4+sha256.Size {
			return h, frames, next - 1, start, nil
		}
		lengthBytes := raw[pos : pos+4]
		lengthDigest := sha256.Sum256(lengthBytes)
		if !bytes.Equal(lengthDigest[:], raw[pos+4:pos+4+sha256.Size]) {
			return h, nil, 0, 0, fmt.Errorf("palace: journal frame header checksum mismatch at byte %d", start)
		}
		n := int(binary.BigEndian.Uint32(lengthBytes))
		pos += 4
		pos += sha256.Size
		if n < 1 || n > 64<<20 {
			return h, nil, 0, 0, errors.New("palace: journal frame length is invalid")
		}
		if len(raw)-pos < n+sha256.Size {
			return h, frames, next - 1, start, nil
		}
		payload := raw[pos : pos+n]
		pos += n
		want := sha256.Sum256(payload)
		if !bytes.Equal(want[:], raw[pos:pos+sha256.Size]) {
			return h, nil, 0, 0, fmt.Errorf("palace: journal checksum mismatch at byte %d", start)
		}
		pos += sha256.Size
		var frame journalFrame
		dec := gob.NewDecoder(bytes.NewReader(payload))
		if err := dec.Decode(&frame); err != nil {
			return h, nil, 0, 0, err
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return h, nil, 0, 0, errors.New("palace: journal frame has trailing gob data")
		}
		if frame.Sequence != next || frame.Database != h.Database {
			return h, nil, 0, 0, errors.New("palace: journal sequence or database mismatch")
		}
		if isStateFrame(frame.Action) {
			if frame.Delta == nil {
				return h, nil, 0, 0, errors.New("palace: journal state frame has no delta")
			}
		} else if (frame.Action != "save" && frame.Action != "delete") || frame.Memory.ID <= 0 {
			return h, nil, 0, 0, errors.New("palace: journal frame action or memory identity is invalid")
		}
		frames = append(frames, frame)
		if next == ^uint64(0) && pos < len(raw) {
			return h, nil, 0, 0, errors.New("palace: journal sequence overflow")
		}
		next++
	}
	return h, frames, next - 1, pos, nil
}

// readJournalHeader reads and checks only a journal's header.
func readJournalHeader(path string) (journalHeader, error) {
	f, err := os.Open(path)
	if err != nil {
		return journalHeader{}, err
	}
	defer f.Close()
	prefix := make([]byte, len(journalMagic)+4)
	if _, err := io.ReadFull(f, prefix); err != nil {
		return journalHeader{}, err
	}
	n := int(binary.BigEndian.Uint32(prefix[len(journalMagic):]))
	if n < 1 || n > 1<<20 {
		return journalHeader{}, errors.New("palace: journal header length is invalid")
	}
	raw := append(prefix, make([]byte, n+sha256.Size)...)
	if _, err := io.ReadFull(f, raw[len(prefix):]); err != nil {
		return journalHeader{}, err
	}
	h, _, err := decodeJournalHeader(raw)
	return h, err
}
