package conversation

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type transcriptIndexRequirement uint8

const (
	transcriptIndexTolerant transcriptIndexRequirement = iota + 1
	transcriptIndexStrict
)

// Reason names the read's purpose. Site uses the conversation lock-site dimension.
type transcriptIndexReadOptions struct {
	Caller, Site, Reason, ReadID string
	Requirement                  transcriptIndexRequirement
	Unsampled                    bool
}

// transcriptIndexReader acquires a qualified cut without holding either
// conversation lock across metadata I/O, catch-up, rebuild or body reads.
// Tolerant acquisition may serve the validated prefix before a torn tail.
// Strict acquisition requires an existing file and clean coverage to captured
// EOF. A strict selector must also check its section's persisted refusals and
// propagate read/close errors before reporting absence.
type transcriptIndexReader interface {
	acquireTranscriptIndex(ctx context.Context, conversationID string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error)
}

// transcriptIndexPin owns the immutable metadata generation and open
// seekable file until Close. Its locators cannot be used with another cut.
// Every operation reports its actual I/O, including work done before errors.
type transcriptIndexPin interface {
	Metadata() transcriptIndexSnapshot
	Locate(ctx context.Context, entryID string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error)
	// Iterate visits metadata only. The visitor returns false to stop.
	Iterate(ctx context.Context, query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error)
	// ReadLine uses ReadAt and checks the binding, extent, ordinal, identity,
	// kind and digest before returning a caller-owned decode.
	ReadLine(ctx context.Context, locator transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error)
	// ReadSectionPage returns caller-owned metadata. An empty page key
	// addresses the section root.
	ReadSectionPage(ctx context.Context, section transcriptIndexSection, page string) ([]byte, transcriptIndexReadReport, error)
	Close() error
}

type transcriptIndexIdentity struct {
	ConversationID string
	TranscriptID   string
	// Sidecar storage assigns stable identities for the actual placement and
	// representation. A logical transcript ID alone cannot identify a file.
	Placement      string
	PlacementEpoch uint64
	Representation string
	FileID         string
	BackingFileID  string // seekable backing identity when distinct from FileID
}

type transcriptIndexBinding struct {
	Identity     transcriptIndexIdentity
	Revision     uint64
	PrefixBytes  int64
	LastOrdinal  int
	LastEntryID  string
	PrefixSHA256 [sha256.Size]byte
}

type transcriptIndexTail struct {
	// Coordinates are in the seekable JSONL representation. Start is the
	// first uncovered byte when Cause is set.
	Start, ObservedEOF int64
	Cause              transcriptIndexCause
}

type transcriptIndexSnapshot struct {
	Binding        transcriptIndexBinding
	CapturedEOF    int64
	DurableBytes   int64
	Tail           transcriptIndexTail
	SidecarVersion uint32
	FoldVersion    uint32
}

// transcriptIndexPosition is the durable portion of a locator. Offset and
// Size are in seekable JSONL bytes, including the final newline. Ordinals
// start at 1. Postings store ordinals so they share this one position table.
type transcriptIndexPosition struct {
	Offset, Size int64
	Ordinal      int
	EntryID      string
	Kind         string
	OperationID  string
	Generation   int64
	Fact         string
	Role         string
	MessageID    string
	At           time.Time
	SHA256       [sha256.Size]byte
}

type transcriptIndexLocator struct {
	transcriptIndexPosition
	Binding transcriptIndexBinding
}

type transcriptIndexPosting uint8

const (
	transcriptIndexAll transcriptIndexPosting = iota
	transcriptIndexByFact
	transcriptIndexByKind
	transcriptIndexByOperation
	transcriptIndexByGeneration
	transcriptIndexByMessage
	transcriptIndexByInboxID
	transcriptIndexByInboxSource
	transcriptIndexByCommand
	transcriptIndexByEvidence
)

// transcriptIndexQuery walks one posting in physical order (reversed when
// NewestFirst is set). Nonzero AfterOrdinal and BeforeOrdinal are exclusive.
// Zero Limit walks the posting until exhausted or the visitor stops.
// Generation is the key for ByGeneration; Key is used by string postings.
type transcriptIndexQuery struct {
	Posting                     transcriptIndexPosting
	Key                         string
	Generation                  int64
	AfterOrdinal, BeforeOrdinal int
	Limit                       int
	NewestFirst                 bool
}

type transcriptIndexCause string

const (
	transcriptIndexMissing            transcriptIndexCause = "missing"
	transcriptIndexPrefixChanged      transcriptIndexCause = "prefix_changed"
	transcriptIndexVersionMismatch    transcriptIndexCause = "version_mismatch"
	transcriptIndexChecksumMismatch   transcriptIndexCause = "checksum_mismatch"
	transcriptIndexBackingMissing     transcriptIndexCause = "backing_missing"
	transcriptIndexTailIncomplete     transcriptIndexCause = "transcript_tail_incomplete"
	transcriptIndexSnapshotChanged    transcriptIndexCause = "transcript_snapshot_changed"
	transcriptIndexEvidenceUnreadable transcriptIndexCause = "transcript_evidence_unreadable"
	transcriptIndexUnavailable        transcriptIndexCause = "transcript_index_unavailable"
)

type transcriptIndexError struct {
	Cause transcriptIndexCause
	Err   error
}

func (e *transcriptIndexError) Error() string {
	if e.Err == nil {
		return string(e.Cause)
	}
	return string(e.Cause) + ": " + e.Err.Error()
}

func (e *transcriptIndexError) Unwrap() error { return e.Err }

type transcriptIndexReadReport struct {
	// Bytes read count the actual bytes delivered by transcript/metadata
	// reads, including buffering and verification, and excluding cache hits.
	// Decode bytes count the input to the canonical decoder, including its
	// newline. LinesDecoded counts successful canonical decodes.
	TranscriptBytesRead, TranscriptBytesDecoded  int64
	LinesDecoded, MetadataBytesRead              int64
	SelectedEntries, TotalEntries                int
	AnchorBytes, SuffixBytes                     int64
	CompressedBytesRead, ExpandedBytes           int64
	StateWait, StateHold, CommitWait, CommitHold time.Duration
	RebuildWait                                  time.Duration
}

const (
	transcriptIndexReadMessage      = "conversation transcript index read"
	transcriptSidecarRebuildMessage = "conversation transcript sidecar rebuild"
)

// transcriptIndexReceipt supplies the common safe-to-log fields for an
// indexed read or rebuild. Cause is a code and carries no transcript payload.
type transcriptIndexReceipt struct {
	Caller, Site, Reason, ReadID string
	Outcome, Sidecar             string
	ConversationID, TranscriptID string
	SidecarVersion               uint32
	CapturedEOF, PrefixBytes     int64
	Elapsed                      time.Duration
	Cause                        transcriptIndexCause
	transcriptIndexReadReport
}

func (r transcriptIndexReceipt) logArgs() []any {
	return []any{
		"module", string(seam.ModuleConversation), "read_id", r.ReadID, "caller", r.Caller, "site", r.Site,
		"reason", r.Reason, "outcome", r.Outcome, "conversation_id", r.ConversationID,
		"transcript_id", r.TranscriptID, "sidecar_version", r.SidecarVersion, "sidecar", r.Sidecar,
		"captured_eof", r.CapturedEOF, "prefix_bytes", r.PrefixBytes,
		"transcript_bytes_read", r.TranscriptBytesRead, "transcript_bytes_decoded", r.TranscriptBytesDecoded,
		"lines_decoded", r.LinesDecoded, "metadata_bytes_read", r.MetadataBytesRead,
		"selected_entries", r.SelectedEntries, "total_entries", r.TotalEntries,
		"anchor_bytes", r.AnchorBytes, "suffix_bytes", r.SuffixBytes,
		"compressed_bytes_read", r.CompressedBytesRead, "expanded_bytes", r.ExpandedBytes,
		"state_wait_ms", r.StateWait.Milliseconds(), "state_hold_ms", r.StateHold.Milliseconds(),
		"commit_wait_ms", r.CommitWait.Milliseconds(), "commit_hold_ms", r.CommitHold.Milliseconds(),
		"rebuild_wait_ms", r.RebuildWait.Milliseconds(), "elapsed_ms", r.Elapsed.Milliseconds(),
		"cause", string(r.Cause),
	}
}

var _ transcriptIndexReader = (*TranscriptFiles)(nil)

// The join connects this entry point to sidecar acquisition. A caller wired
// before that connection receives a typed refusal.
func (*TranscriptFiles) acquireTranscriptIndex(ctx context.Context, _ string, _ transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, transcriptIndexReadReport{}, err
	}
	return nil, transcriptIndexReadReport{}, &transcriptIndexError{Cause: transcriptIndexUnavailable}
}
