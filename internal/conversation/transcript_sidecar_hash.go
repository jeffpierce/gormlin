package conversation

import (
	"bytes"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"errors"
	"hash"
	"os"
)

// Persist SHA-256 only at a block boundary. Go's marshaled hash otherwise
// includes pending bytes from the canonical line. Recover at most 63 bytes
// from the pinned file to resume at the exact checkpoint.
type transcriptSidecarDigest struct {
	hash hash.Hash
	tail [sha256.BlockSize]byte
	n    int
}

func (d *transcriptSidecarDigest) add(raw []byte) {
	if d.n != 0 {
		n := copy(d.tail[d.n:], raw)
		d.n += n
		raw = raw[n:]
		if d.n < sha256.BlockSize {
			return
		}
		_, _ = d.hash.Write(d.tail[:])
		d.n = 0
	}
	whole := len(raw) - len(raw)%sha256.BlockSize
	_, _ = d.hash.Write(raw[:whole])
	d.n = copy(d.tail[:], raw[whole:])
}

func (d *transcriptSidecarDigest) checkpoint(m *transcriptSidecarManifest) error {
	state, err := d.hash.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return err
	}
	m.HashState = state
	_, _ = d.hash.Write(d.tail[:d.n])
	copy(m.Snapshot.Binding.PrefixSHA256[:], d.hash.Sum(nil))
	return nil
}

func (m transcriptSidecarManifest) blockHash() (hash.Hash, error) {
	digest := sha256.New()
	prefix := m.Snapshot.Binding.PrefixBytes
	state := m.HashState
	if len(state) < 8 || binary.BigEndian.Uint64(state[len(state)-8:]) != uint64(prefix-prefix%sha256.BlockSize) ||
		digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(state) != nil ||
		prefix%sha256.BlockSize == 0 && !bytes.Equal(digest.Sum(nil), m.Snapshot.Binding.PrefixSHA256[:]) {
		return nil, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid transcript hash state"))
	}
	return digest, nil
}

func (m transcriptSidecarManifest) resumeHash(file *os.File, report *transcriptIndexReadReport) (*transcriptSidecarDigest, error) {
	digest, err := m.blockHash()
	if err != nil {
		return nil, err
	}
	d := &transcriptSidecarDigest{hash: digest}
	prefix := m.Snapshot.Binding.PrefixBytes
	d.n = int(prefix % sha256.BlockSize)
	if d.n == 0 {
		return d, nil
	}
	n, err := file.ReadAt(d.tail[:d.n], prefix-int64(d.n))
	report.TranscriptBytesRead += int64(n)
	report.AnchorBytes += int64(n)
	if err != nil {
		return nil, sidecarFailure(transcriptIndexEvidenceUnreadable, err)
	}
	check, err := m.blockHash()
	if err != nil {
		return nil, err
	}
	_, _ = check.Write(d.tail[:d.n])
	if !bytes.Equal(check.Sum(nil), m.Snapshot.Binding.PrefixSHA256[:]) {
		return nil, sidecarFailure(transcriptIndexPrefixChanged, errors.New("resume hash differs from checkpoint fingerprint"))
	}
	return d, nil
}
