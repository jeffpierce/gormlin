package conversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
)

// A section owns its payload schema and page keys. All roots in a checkpoint
// belong to the same complete-line cut, including roots reused from a prior
// publication. The storage seat owns the on-disk encoding and atomic install.
type transcriptIndexSection string

const (
	transcriptIndexEntriesSection   transcriptIndexSection = "entries"
	transcriptIndexPostingsSection  transcriptIndexSection = "postings"
	transcriptIndexCommittedSection transcriptIndexSection = "committed"
	transcriptIndexCatalogSection   transcriptIndexSection = "catalog"
	transcriptIndexSummarySection   transcriptIndexSection = "summary"
	transcriptIndexInboxSection     transcriptIndexSection = "inbox"
	transcriptIndexDiscordSection   transcriptIndexSection = "discord"
	transcriptIndexEvidenceSection  transcriptIndexSection = "evidence"
)

type transcriptIndexPageRef struct {
	Key    string
	Size   int64
	SHA256 [sha256.Size]byte
}

type transcriptIndexSectionRef struct {
	Section transcriptIndexSection
	Version uint32
	Root    transcriptIndexPageRef
}

type transcriptIndexCheckpoint struct {
	// The published snapshot's prefix must be at or below its confirmed
	// durable watermark. Its EOF may include uncovered bytes.
	Snapshot transcriptIndexSnapshot
	// Storage binds the checkpoint to the file's observed size/change stamp.
	// SourceSize is in the canonical representation (compressed for gzip).
	SourceSize  int64
	ChangeStamp string
	HashState   []byte // resumable SHA-256 state at Snapshot.Binding.PrefixBytes
	Sections    []transcriptIndexSectionRef
}

// A fold refusal is persisted separately from the canonical scan's status.
// The first refusal stays at its original physical ordinal.
type transcriptIndexFoldRefusal struct {
	Cause   transcriptIndexCause
	Ordinal int
}

// transcriptIndexCompleteLine packages one validated decode with the exact
// complete bytes and their position in the target cut. Raw is borrowed for
// the apply call; folds retain only derived metadata and references.
type transcriptIndexCompleteLine struct {
	Line     transcriptFileLine
	Position transcriptIndexPosition
	Raw      []byte
}

// transcriptIndexApplier works on a private candidate publication.
// Apply advances entries and folds once per complete line in physical order.
// A fold-specific refusal is recorded in its section and canonical indexing
// can continue. An Apply error prevents publishing the candidate. The writer
// installs the entire accepted batch together.
// PreflightAppend checks a prospective result/head against preceding fold
// state and result uniqueness. It leaves the candidate and watermark
// untouched and runs before the canonical append.
type transcriptIndexApplier interface {
	PreflightAppend(ctx context.Context, complete transcriptIndexCompleteLine) error
	Apply(ctx context.Context, complete transcriptIndexCompleteLine) error
}

// decodeTranscriptIndexLine reuses canonical validation and legacy operation
// normalization. The streaming caller handles EOF and I/O errors and passes
// only complete records here. Duplicate identity is checked at apply time.
func decodeTranscriptIndexLine(identity transcriptIndexIdentity, offset int64, ordinal int, raw []byte) (transcriptIndexCompleteLine, error) {
	if offset < 0 || ordinal < 1 || int64(len(raw)) > math.MaxInt64-offset {
		return transcriptIndexCompleteLine{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable,
			Err: fmt.Errorf("invalid transcript position at ordinal %d, offset %d", ordinal, offset)}
	}
	newline := bytes.IndexByte(raw, '\n')
	if newline < 0 {
		return transcriptIndexCompleteLine{}, &transcriptIndexError{Cause: transcriptIndexTailIncomplete}
	}
	if newline != len(raw)-1 {
		return transcriptIndexCompleteLine{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable,
			Err: fmt.Errorf("multiple transcript lines at ordinal %d", ordinal)}
	}
	line, err := decodeTranscriptLine(raw, ordinal, identity.ConversationID, identity.TranscriptID)
	if err != nil {
		return transcriptIndexCompleteLine{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	position := transcriptIndexPosition{
		Offset: offset, Size: int64(len(raw)), Ordinal: ordinal,
		EntryID: line.EntryID, Kind: line.Kind, OperationID: line.OperationID,
		Generation: line.ConversationGeneration, Fact: line.Fact, Role: line.Role,
		At: line.At, SHA256: sha256.Sum256(raw),
	}
	if line.Message != nil {
		position.MessageID = line.Message.MessageID
	}
	return transcriptIndexCompleteLine{Line: line, Position: position, Raw: raw}, nil
}
