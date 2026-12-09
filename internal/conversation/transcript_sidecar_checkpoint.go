package conversation

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	transcriptSidecarVersion       = 2
	transcriptSidecarFoldVersion   = 2
	transcriptSidecarManifestLimit = 256 << 10
	transcriptSidecarPageLimit     = 16 << 20
)

type transcriptSidecarExtent struct {
	Offset, Size int64
	SHA256       [sha256.Size]byte
}

// The small checksummed manifest is the only mutable name. Index and section
// pages are immutable extents in a generation-specific append-only file.
type transcriptSidecarManifest struct {
	transcriptIndexCheckpoint
	Data                                string
	DataEnd                             int64
	BackingStamp                        string
	FirstAnchor, LastAnchor, TailAnchor [sha256.Size]byte
	Buckets                             [256]transcriptSidecarExtent
}

func transcriptSidecarPath(path string) string { return path + ".idx" }

func sidecarSibling(path, name, suffix string) string {
	// Only generation-specific siblings created by storage may be opened or retired.
	if filepath.Base(name) != name || !strings.HasPrefix(name, filepath.Base(transcriptSidecarPath(path))+".") ||
		!strings.HasSuffix(name, ".pages") {
		return ""
	}
	return filepath.Join(filepath.Dir(path), name+suffix)
}

func readSidecarRecord(path string, target any, report *transcriptIndexReadReport) error {
	file, err := openTranscriptScanFile(path)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(file, transcriptSidecarManifestLimit+1))
	report.MetadataBytesRead += int64(len(raw))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if len(raw) < sha256.Size || len(raw) > transcriptSidecarManifestLimit {
		return sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid metadata record size"))
	}
	body := raw[sha256.Size:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(raw[:sha256.Size], sum[:]) {
		return sidecarFailure(transcriptIndexChecksumMismatch, nil)
	}
	if err := json.Unmarshal(body, target); err != nil {
		return sidecarFailure(transcriptIndexChecksumMismatch, err)
	}
	return nil
}

func stageSidecarRecord(path string, record any) (string, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	if len(raw)+sha256.Size > transcriptSidecarManifestLimit {
		return "", errors.New("transcript metadata manifest exceeds size limit")
	}
	sum := sha256.Sum256(raw)
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return "", err
	}
	_, err = file.Write(append(sum[:], raw...))
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		retireSidecarFile(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func (m transcriptSidecarManifest) validate() error {
	s := m.Snapshot
	prefix := s.Binding.PrefixBytes
	if s.SidecarVersion != transcriptSidecarVersion || s.FoldVersion != transcriptSidecarFoldVersion {
		return sidecarFailure(transcriptIndexVersionMismatch, nil)
	}
	if prefix < 0 || prefix != s.DurableBytes || prefix > s.CapturedEOF || s.Binding.LastOrdinal < 0 ||
		(prefix == 0) != (s.Binding.LastOrdinal == 0) || (prefix == 0) != (s.Binding.LastEntryID == "") ||
		m.SourceSize < 0 || m.DataEnd < 0 ||
		(s.Tail.Cause == "" && prefix != s.CapturedEOF) ||
		(s.Tail.Cause != "" && (s.Tail.Cause != transcriptIndexTailIncomplete ||
			s.Tail.Start != prefix || s.Tail.ObservedEOF != s.CapturedEOF || prefix == s.CapturedEOF)) {
		return sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid checkpoint coordinates"))
	}
	_, err := m.blockHash()
	return err
}

func readSidecarExtent(file *os.File, end int64, ref transcriptSidecarExtent, report *transcriptIndexReadReport) ([]byte, error) {
	if ref.Size <= 0 || ref.Size > transcriptSidecarPageLimit || ref.Offset < 0 || ref.Offset > end-ref.Size {
		return nil, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid metadata extent"))
	}
	raw := make([]byte, ref.Size)
	n, err := file.ReadAt(raw, ref.Offset)
	report.MetadataBytesRead += int64(n)
	if err != nil || sha256.Sum256(raw) != ref.SHA256 {
		return nil, sidecarFailure(transcriptIndexChecksumMismatch, err)
	}
	return raw, nil
}

func writeSidecarExtent(file *os.File, end *int64, raw []byte) (transcriptSidecarExtent, error) {
	if len(raw) == 0 || len(raw) > transcriptSidecarPageLimit {
		return transcriptSidecarExtent{}, fmt.Errorf("invalid metadata page size %d", len(raw))
	}
	ref := transcriptSidecarExtent{Offset: *end, Size: int64(len(raw)), SHA256: sha256.Sum256(raw)}
	if _, err := file.WriteAt(raw, ref.Offset); err != nil {
		return transcriptSidecarExtent{}, err
	}
	*end += ref.Size
	return ref, nil
}
