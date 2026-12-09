package conversation

import (
	"errors"
	"os"
	"sync"
)

// Checksums are verified lazily by readers. A failed page read poisons this
// generation so the next acquisition performs the single-flight repair.
var damagedSidecarGenerations sync.Map

func (p *transcriptSidecarPin) rememberDamagedPage(err error) {
	if err != nil && sidecarCause(err) == transcriptIndexChecksumMismatch {
		damagedSidecarGenerations.Store(p.data.Name(), struct{}{})
	}
}

func sidecarOwnersMatch(m *transcriptSidecarManifest, conversationID, transcriptID string) bool {
	id := m.Snapshot.Binding.Identity
	return id.ConversationID == conversationID && id.TranscriptID == transcriptID
}

func qualifySidecar(file *os.File, source transcriptSidecarSource, id, transcriptID string, m *transcriptSidecarManifest, manifestErr error) (*transcriptSidecarPin, transcriptIndexCause, error) {
	if errors.Is(manifestErr, os.ErrNotExist) {
		return nil, transcriptIndexMissing, nil
	}
	if manifestErr != nil {
		if cause := sidecarCause(manifestErr); cause == transcriptIndexChecksumMismatch {
			return nil, cause, nil
		}
		return nil, "", sidecarFailure(transcriptIndexEvidenceUnreadable, manifestErr)
	}
	if err := m.validate(); err != nil {
		return nil, sidecarCause(err), nil
	}
	i := m.Snapshot.Binding.Identity
	if !sidecarOwnersMatch(m, id, transcriptID) ||
		i.Representation != "plain" && i.Representation != "gzip" || !source.matches(m) ||
		!source.gzip && m.Snapshot.CapturedEOF != source.size {
		return nil, transcriptIndexPrefixChanged, nil
	}
	pin, cause := pinSidecarFiles(file, source, m)
	return pin, cause, nil
}

func pinSidecarFiles(file *os.File, source transcriptSidecarSource, m *transcriptSidecarManifest) (*transcriptSidecarPin, transcriptIndexCause) {
	dataPath := sidecarSibling(source.path, m.Data, "")
	if dataPath == "" {
		return nil, transcriptIndexChecksumMismatch
	}
	if _, damaged := damagedSidecarGenerations.Load(dataPath); damaged {
		return nil, transcriptIndexChecksumMismatch
	}
	data, err := openTranscriptScanFile(dataPath)
	if err != nil {
		return nil, transcriptIndexChecksumMismatch
	}
	info, err := data.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < m.DataEnd {
		closeUnpinnedSidecar(data)
		return nil, transcriptIndexChecksumMismatch
	}
	seekable := file
	if source.gzip {
		seekable, err = openTranscriptScanFile(dataPath + ".backing")
		if err != nil {
			closeUnpinnedSidecar(data)
			return nil, transcriptIndexBackingMissing
		}
		backing, err := observeSidecarFile(source.path, seekable, false)
		if err != nil || backing.fileID != m.Snapshot.Binding.Identity.BackingFileID ||
			backing.stamp != m.BackingStamp || backing.size != m.Snapshot.CapturedEOF {
			closeUnpinnedSidecar(data, seekable)
			return nil, transcriptIndexBackingMissing
		}
	}
	return &transcriptSidecarPin{file: seekable, data: data, manifest: *m}, ""
}

func (p *transcriptSidecarPin) closeMetadataAndBacking(source *os.File) error {
	if p.file != source {
		return p.Close()
	}
	return p.data.Close()
}
