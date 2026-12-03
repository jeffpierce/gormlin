package palace

// engine_digests.go — the Generation token, computed where the bytes are
// already in hand instead of by re-reading and re-hashing the whole database
// on every view (gormlin_bugs:580 cost 2).
//
// Token v2 is SHA-256 over a tag, the snapshot's length and SHA-256, and the
// journal's length and SHA-256. The snapshot hash is taken while a checkpoint
// streams the snapshot to disk (the journal header needs that same hash), or
// once when the database is loaded; the journal hash is extended frame by
// frame as frames are appended. A database without a journal keeps v1's token
// (the snapshot's own SHA-256), which is identical.
//
// Like v1, the token is a pure function of the two files' bytes: equal bytes
// give an equal token in any Store, and any changed byte changes it. Every
// consumer that keeps a Generation keeps it in memory for one process (the
// similarity coverage file is disposable and never read on restart,
// similarity_coverage_disk.go), and a Sequence is per Store lifetime anyway, so
// the switch from v1 costs no rebuild a restart did not already cost.

import (
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
)

const generationTokenTag = "gormlin-palace-generation-v2\x00"

type engineDigests struct {
	snapshotBytes int64
	snapshotSum   [sha256.Size]byte
	journal       bool
	journalBytes  int64
	journalSum    [sha256.Size]byte
	journalState  []byte // the SHA-256 state after the journal's bytes, so an append extends it
}

func (d engineDigests) snapshotDigest() string { return hex.EncodeToString(d.snapshotSum[:]) }

func (d engineDigests) token() string {
	if !d.journal {
		return d.snapshotDigest()
	}
	h := sha256.New()
	_, _ = io.WriteString(h, generationTokenTag)
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(d.snapshotBytes))
	_, _ = h.Write(n[:])
	_, _ = h.Write(d.snapshotSum[:])
	binary.BigEndian.PutUint64(n[:], uint64(d.journalBytes))
	_, _ = h.Write(n[:])
	_, _ = h.Write(d.journalSum[:])
	return hex.EncodeToString(h.Sum(nil))
}

// setJournal records the whole journal's bytes; present false records that
// the database has no journal file.
func (d *engineDigests) setJournal(raw []byte, present bool) error {
	d.journal, d.journalBytes, d.journalState, d.journalSum = present, 0, nil, [sha256.Size]byte{}
	if !present {
		return nil
	}
	return d.hashJournal(sha256.New(), raw)
}

// extendJournal records appended bytes at the journal's end.
func (d *engineDigests) extendJournal(appended []byte) error {
	if !d.journal || d.journalState == nil {
		return errors.New("palace: journal digest has no recorded state to extend")
	}
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(d.journalState); err != nil {
		return err
	}
	return d.hashJournal(h, appended)
}

func (d *engineDigests) hashJournal(h hash.Hash, raw []byte) error {
	_, _ = h.Write(raw)
	state, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return err
	}
	copy(d.journalSum[:], h.Sum(nil))
	d.journalState, d.journalBytes = state, d.journalBytes+int64(len(raw))
	return nil
}

// generationTokenFromBytes is the token of a database read straight from its
// files, for a caller that holds the bytes rather than a published engine.
func generationTokenFromBytes(snapshotRaw, journalRaw []byte, journalPresent bool) string {
	d := engineDigests{snapshotBytes: int64(len(snapshotRaw)), snapshotSum: sha256.Sum256(snapshotRaw)}
	if err := d.setJournal(journalRaw, journalPresent); err != nil {
		return ""
	}
	return d.token()
}
