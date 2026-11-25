package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// tailSnapshot is captureHistory answered from a line index of the plain
// transcript file, with no parse of the whole file. declined is non-empty when
// the index cannot answer this read exactly (the caller then parses and logs
// the reason); err is a real answer (a cancelled read, a stale cursor, a
// refused frame set). The caller holds the conversation lock, so no append
// changes the file during the read; a transcript already parsed in memory is
// left to the parsed path, which costs nothing.
func (f *TranscriptFiles) tailSnapshot(ctx context.Context, attachment seam.ConversationAttachment, cursor historyCursor, frames []seam.ConversationFrame) (out historySnapshot, declined string, err error) {
	conversationID := string(attachment.ConversationID)
	session, declined, err := f.openTail(conversationID)
	if session == nil {
		return out, declined, err
	}
	defer session.file.Close()
	ix, reader, transcriptID := session.ix, session.reader, session.reader.transcriptID
	lines := len(ix.lines)
	first := cursor.TranscriptID == ""
	if first {
		cursor = historyCursor{AttachmentID: attachment.AttachmentID, TranscriptID: transcriptID, SnapshotLine: lines,
			SnapshotEntry: ix.env(lines).entryID, BeforeLine: lines + 1}
	} else if cursor.AttachmentID != attachment.AttachmentID || cursor.TranscriptID != transcriptID ||
		cursor.SnapshotLine < 1 || cursor.SnapshotLine > lines || ix.env(cursor.SnapshotLine).entryID != cursor.SnapshotEntry {
		return out, "", historyCursorStale()
	}
	page, err := reader.walk(ctx, cursor.BeforeLine-1, cursor.SnapshotLine, historyLimit(ctx), historySelectBytes, first, true)
	if err != nil {
		declined, err = declineOrError(err)
		return out, declined, err
	}
	out.base, out.groups = cursor, page.groups
	if page.nextBefore > 0 {
		out.next = cursor
		out.next.BeforeLine = page.nextBefore
	}
	if first {
		pos := ix.lastFact[factRoot]
		if pos == 0 {
			return out, "no_root_fact", nil
		}
		line, err := reader.line(pos)
		var root ConversationRoot
		if err != nil || json.Unmarshal(line.Value, &root) != nil {
			return out, "root_fact_unreadable", nil
		}
		out.coordinate = seam.ConversationCoordinate{ConversationID: attachment.ConversationID, StandingAgentID: seam.OpaqueID(root.StandingAgentID),
			HeadID: seam.OpaqueID(page.head.HeadID), Generation: int(page.head.Generation)}
		if out.pending, err = tailPendingFrames(frames, ix); err != nil {
			return out, "", err
		}
	}
	out.read = historyReadStats{source: "tail", indexMS: session.indexMS, fileBytes: ix.end, fileLines: lines,
		decodedLines: reader.decoded, decodedBytes: reader.decodedBytes}
	return out, "", nil
}

// tailSession is an open transcript file with its line index.
type tailSession struct {
	file    *os.File
	ix      *lineIndex
	reader  *tailReader
	indexMS int64
}

// openTail indexes the conversation's plain transcript file. A nil session
// comes with the reason the index cannot be used (declined) or a real error.
// The caller closes session.file and holds the conversation lock.
func (f *TranscriptFiles) openTail(conversationID string) (*tailSession, string, error) {
	if f.openState(conversationID) != nil {
		return nil, "state_cached", nil
	}
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return nil, "", err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "no_plain_file", nil // absent, or archived compressed
		}
		return nil, "open_" + err.Error(), nil
	}
	began := time.Now()
	ix, reason, err := buildLineIndex(file, conversationID, transcriptID)
	if err != nil || reason != "" || len(ix.lines) == 0 {
		file.Close()
		switch {
		case err != nil:
			return nil, "index_read_" + err.Error(), nil
		case reason != "":
			return nil, reason, nil
		}
		return nil, "empty_file", nil
	}
	return &tailSession{file: file, ix: ix, indexMS: time.Since(began).Milliseconds(),
		reader: &tailReader{file: file, ix: ix, conversationID: conversationID, transcriptID: transcriptID}}, "", nil
}

// declineOrError splits what a walk returned: a tailDecline is the index
// saying it cannot answer; anything else (a cancelled context) is the answer.
func declineOrError(err error) (string, error) {
	var decline tailDecline
	if errors.As(err, &decline) {
		return string(decline), nil
	}
	return "", err
}

// tailPendingFrames is historyPendingFrames for a current-protocol read: a
// delivery frame whose operation has a result line belongs to history.
func tailPendingFrames(frames []seam.ConversationFrame, ix *lineIndex) ([]seam.ConversationFrame, error) {
	var pending []seam.ConversationFrame
	for _, frame := range frames {
		if _, closed := ix.result[string(frame.OperationID)]; closed {
			continue
		}
		if frame.SchemaVersion == seam.SchemaHostPromptMetadata || frame.EventKey == "host-sent-keyframe" {
			continue
		}
		if len(pending) == 10000 {
			return nil, journalError(seam.CodeProtocolUnqualified, "hydration_frame_limit", "Pending frame history exceeds the hydration limit; paginated recovery is required.")
		}
		pending = append(pending, frame)
	}
	return pending, nil
}
