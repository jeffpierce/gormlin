package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"
)

type indexedFactRead struct {
	pin transcriptIndexPin
	transcriptIndexReceipt
}

func (r *indexedFactRead) count(io transcriptIndexReadReport) {
	r.TranscriptBytesRead += io.TranscriptBytesRead
	r.TranscriptBytesDecoded += io.TranscriptBytesDecoded
	r.LinesDecoded += io.LinesDecoded
	r.MetadataBytesRead += io.MetadataBytesRead
	r.AnchorBytes += io.AnchorBytes
	r.SuffixBytes += io.SuffixBytes
	r.CompressedBytesRead += io.CompressedBytesRead
	r.ExpandedBytes += io.ExpandedBytes
	r.StateWait += io.StateWait
	r.StateHold += io.StateHold
	r.CommitWait += io.CommitWait
	r.CommitHold += io.CommitHold
	r.RebuildWait += io.RebuildWait
}

func indexedFactReason(caller string) string {
	switch caller {
	case "fact_lines":
		return "commit"
	case "catalog_facts", "boot_summary", "activity":
		return "boot_pass:" + caller
	default:
		return caller
	}
}

func withIndexedFactRead(ctx context.Context, reader transcriptIndexReader, id, caller, name string, limit int,
	requirement transcriptIndexRequirement, read func(*indexedFactRead) error) (err error) {
	started := time.Now()
	opts := transcriptIndexReadOptions{Caller: caller, Site: caller, Reason: indexedFactReason(caller), ReadID: newUUID(), Requirement: requirement}
	r := indexedFactRead{transcriptIndexReceipt: transcriptIndexReceipt{
		Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason, ReadID: opts.ReadID,
		ConversationID: id, Outcome: "read",
	}}
	defer func() {
		level := slog.LevelDebug
		switch {
		case isMissingIndexedTranscript(err) && r.pin == nil:
			r.Outcome, r.Cause = "missing", transcriptIndexMissing
		case err != nil:
			r.Outcome, r.Cause = "refused", transcriptIndexEvidenceUnreadable
			var typed *transcriptIndexError
			if errors.As(err, &typed) {
				r.Cause = typed.Cause
			}
			level = slog.LevelWarn
		case r.Outcome == "missing":
		case r.Cause != "":
			r.Outcome = "qualified_prefix"
		case r.SelectedEntries == 0:
			r.Outcome = "absent"
		}
		r.Elapsed = time.Since(started)
		slog.Default().Log(ctx, level, transcriptIndexReadMessage, append(r.logArgs(),
			"fact", name, "limit", limit, "validated_absence", r.Outcome == "absent")...)
	}()
	r.TranscriptID, _ = TranscriptID(id)
	pin, io, err := reader.acquireTranscriptIndex(ctx, id, opts)
	r.count(io)
	if err != nil {
		if isMissingIndexedTranscript(err) && requirement == transcriptIndexTolerant {
			r.Outcome, r.Cause = "missing", transcriptIndexMissing
			return nil
		}
		return err
	}
	r.pin = pin
	defer func() {
		if closeErr := pin.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close transcript index pin: %w", closeErr))
		}
	}()
	cut := pin.Metadata()
	r.TranscriptID = cut.Binding.Identity.TranscriptID
	r.SidecarVersion = cut.SidecarVersion
	r.Sidecar = "indexed"
	r.CapturedEOF, r.PrefixBytes = cut.CapturedEOF, cut.Binding.PrefixBytes
	r.TotalEntries = cut.Binding.LastOrdinal
	r.Cause = cut.Tail.Cause
	return read(&r)
}

// Only a canonical source miss is an empty tolerant view. A typed sidecar
// or seekable backing failure can also wrap os.ErrNotExist.
func isMissingIndexedTranscript(err error) bool {
	var typed *transcriptIndexError
	return errors.Is(err, os.ErrNotExist) && (!errors.As(err, &typed) || typed.Cause == transcriptIndexMissing)
}

func (r *indexedFactRead) section(ctx context.Context, section transcriptIndexSection, key string, out any) error {
	page, io, err := r.pin.ReadSectionPage(ctx, section, key)
	r.count(io)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(page, out); err != nil {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("decode %s metadata: %w", section, err)}
	}
	return nil
}

// readIndexedFactValues walks only the named posting. One extra locator proves
// more without opening another body. Values belong to the caller.
func readIndexedFactValues(ctx context.Context, reader transcriptIndexReader, id, name, caller string,
	limit int, newest bool) ([]json.RawMessage, bool, error) {
	var out []json.RawMessage
	var more bool
	err := withIndexedFactRead(ctx, reader, id, caller, name, limit, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var err error
		out, more, err = r.factValues(ctx, name, limit, newest)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	if newest {
		slices.Reverse(out)
	}
	return out, more, nil
}

func (r *indexedFactRead) factValues(ctx context.Context, name string, limit int, newest bool) ([]json.RawMessage, bool, error) {
	var out []json.RawMessage
	var more bool
	query := transcriptIndexQuery{Posting: transcriptIndexByFact, Key: name, NewestFirst: newest}
	io, err := r.pin.Iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
		if limit > 0 && len(out) == limit {
			more = true
			return false, nil
		}
		r.SelectedEntries++
		line, io, err := r.pin.ReadLine(ctx, loc)
		r.count(io)
		if err != nil {
			return false, err
		}
		if line.Kind != factKinds || line.Fact != name {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("fact posting points to a different fact")}
		}
		out = append(out, line.Value)
		return true, nil
	})
	r.count(io)
	return out, more, err
}
