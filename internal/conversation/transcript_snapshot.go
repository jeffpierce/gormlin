package conversation

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// ReadTranscriptSnapshot is the explicit materializing compatibility API.
func ReadTranscriptSnapshot(ctx context.Context, root, conversationID string) (out Transcript, err error) {
	err = StreamTranscriptSnapshot(ctx, root, conversationID, func(header Transcript, _ int) error {
		out = header
		return nil
	}, func(message Message) error {
		out.Messages = append(out.Messages, message)
		return nil
	})
	if err != nil {
		return Transcript{}, err
	}
	return out, nil
}

// StreamTranscriptSnapshot validates the whole canonical file before emitting
// the header, retaining only projection metadata. It then streams those exact
// committed messages from the pinned file, one body at a time.
func StreamTranscriptSnapshot(ctx context.Context, root, conversationID string, header func(Transcript, int) error, emit func(Message) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	filesRoot, err := filestore.New(root, nil)
	if err != nil {
		return err
	}
	if conversationID == "" {
		routes := map[string]string{}
		if _, err = settingsfile.New(filesRoot, nil).Read(sectionStandingRoutes, &routes); err != nil {
			return fmt.Errorf("read standing main route: %w", err)
		}
		conversationID = routes[StandingAgentID]
		if conversationID == "" {
			return errors.New("standing main route is missing; read-only dump does not initialize a conversation")
		}
	}
	folder := &TranscriptFiles{root: filepath.Join(root, "transcripts"), quiet: true}
	path, id, err := folder.path(conversationID)
	if err != nil {
		return err
	}
	began := time.Now()
	receipt := transcriptIndexReceipt{Caller: "operator_history", Site: "transcript_dump", Reason: "export", ReadID: newUUID(),
		ConversationID: conversationID, TranscriptID: id, Sidecar: "ephemeral"}
	defer func() {
		receipt.Outcome = "served"
		receipt.Elapsed = time.Since(began)
		if err != nil {
			receipt.Outcome = "refused"
			receipt.Cause = transcriptIndexEvidenceUnreadable
			var typed *transcriptIndexError
			if errors.As(err, &typed) {
				receipt.Cause = typed.Cause
			}
		}
		slog.InfoContext(ctx, transcriptIndexReadMessage, append(receipt.logArgs(), "receipt", true)...)
	}()
	stream, compressed, err := openTranscriptStream(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stream.Close()) }()
	var source io.ReaderAt
	var spool *os.File
	if compressed {
		// The gzip reader owns this exact input handle, so its offset is
		// the compressed bytes fetched (including decoder read-ahead).
		gzipFile := stream.(*gzipReadCloser).file
		defer func() {
			count, seekErr := gzipFile.Seek(0, io.SeekCurrent)
			receipt.CompressedBytesRead = count
			err = errors.Join(err, seekErr)
		}()
		spool, err = os.CreateTemp("", "gormlin-transcript-dump-*")
		if err != nil {
			return err
		}
		defer func() {
			err = errors.Join(err, spool.Close(), os.Remove(spool.Name()))
		}()
		source = spool
	} else {
		source = stream.(*os.File)
	}
	fold := newHistoryIndexFold(conversationID)
	seen := make(map[string]struct{})
	identity := transcriptIndexIdentity{ConversationID: conversationID, TranscriptID: id}
	reader := bufio.NewReaderSize(stream, 64<<10)
	var offset int64
	for ordinal := 1; ; ordinal++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, readErr := reader.ReadBytes('\n')
		receipt.TranscriptBytesRead += int64(len(raw))
		if compressed {
			receipt.ExpandedBytes += int64(len(raw))
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return readErr
			}
			if len(raw) != 0 {
				return &transcriptIndexError{Cause: transcriptIndexTailIncomplete, Err: fmt.Errorf("conversation transcript %q has an incomplete final line %d; read-only dump did not repair it", id, ordinal)}
			}
			break
		}
		receipt.TranscriptBytesDecoded += int64(len(raw))
		complete, err := decodeTranscriptIndexLine(identity, offset, ordinal, raw)
		if err != nil {
			return err
		}
		receipt.LinesDecoded++
		if _, exists := seen[complete.Position.EntryID]; exists {
			return fmt.Errorf("conversation transcript %q repeats entry %s", id, complete.Position.EntryID)
		}
		seen[complete.Position.EntryID] = struct{}{}
		fold.apply(complete)
		if spool != nil {
			if _, err := spool.Write(raw); err != nil {
				return err
			}
		}
		offset += int64(len(raw))
		receipt.PrefixBytes, receipt.CapturedEOF = offset, offset
		receipt.TotalEntries = ordinal
	}
	if fold.root.Refusal.Cause != "" {
		return &transcriptIndexError{Cause: fold.root.Refusal.Cause, Err: fmt.Errorf("invalid publication at line %d", fold.root.Refusal.Ordinal)}
	}
	rollover := rolloverFact{View: seam.ContextRollover{Phase: fold.root.RolloverPhase, CommandID: fold.root.RolloverCommand}}
	if fold.root.RootInvalid || fold.root.RolloverInvalid {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("invalid root or rollover fact for %s", conversationID)}
	}
	if fold.root.Owner == "" {
		return snapshotIncomplete(conversationID, rollover, "root")
	}
	head := fold.root.Head
	if head.HeadID == "" {
		return snapshotIncomplete(conversationID, rollover, "head")
	}
	if err := header(Transcript{ConversationID: conversationID, StandingAgentID: fold.root.Owner, HeadID: head.HeadID, Generation: head.Generation}, 2*fold.root.Pairs); err != nil {
		return err
	}
	for _, index := range fold.pairs {
		for _, pos := range fold.groups[index].Pair {
			if err := ctx.Err(); err != nil {
				return err
			}
			raw := make([]byte, pos.Size)
			n, err := source.ReadAt(raw, pos.Offset)
			receipt.TranscriptBytesRead += int64(n)
			if err != nil {
				return err
			}
			if sha256.Sum256(raw) != pos.SHA256 {
				return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
			}
			receipt.TranscriptBytesDecoded += int64(n)
			line, err := decodeTranscriptLine(raw, pos.Ordinal, conversationID, id)
			if err != nil {
				return err
			}
			receipt.LinesDecoded++
			receipt.SelectedEntries++
			if err := emit(sharedMessage(line.Message)); err != nil {
				return err
			}
		}
	}
	return nil
}

func snapshotIncomplete(id string, rollover rolloverFact, missing string) error {
	if rollover.View.Phase == "committed" {
		return fmt.Errorf("conversation %q has committed rollover %q but no durable %s; read-only dump did not settle its successor", id, rollover.View.CommandID, missing)
	}
	return fmt.Errorf("conversation %q has no durable %s; read-only dump did not initialize or repair it", id, missing)
}
