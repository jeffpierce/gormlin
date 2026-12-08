package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const conversationHistoryLimit = 20

type historyGroup struct {
	line      transcriptFileLine
	pair      [2]transcriptFileLine
	admission transcriptFileLine
	position  int
	index     int
}

type historySnapshot struct {
	coordinate seam.ConversationCoordinate
	groups     []historyGroup
	next, base historyCursor
	pending    []seam.ConversationFrame
	full       bool
	read       historyReadStats
	readID     string
}

// captureHistory acquires a cut outside the conversation locks. Its cursor
// pins the original boundary even when the index has since advanced.
func (f *TranscriptFiles) captureHistory(ctx context.Context, attachment seam.ConversationAttachment, cursor historyCursor, frames []seam.ConversationFrame, legacy bool) (historySnapshot, error) {
	if legacy {
		return historySnapshot{}, historyRefreshRequired()
	}
	return captureIndexedHistory(ctx, f, attachment, cursor, frames)
}

func captureIndexedHistory(ctx context.Context, source transcriptIndexReader, attachment seam.ConversationAttachment, cursor historyCursor, frames []seam.ConversationFrame) (out historySnapshot, err error) {
	reason := "backfill"
	first := cursor.TranscriptID == ""
	if first {
		reason = "first"
	}
	read, finish, err := openHistoryIndex(ctx, source, string(attachment.ConversationID), "history_snapshot", reason, transcriptIndexTolerant)
	defer func() { finish(&err, out.base); out.read, out.readID = read.stats(), read.readID }()
	if err != nil {
		return out, err
	}
	b := read.snapshot.Binding
	if first {
		cursor = historyCursor{AttachmentID: attachment.AttachmentID, TranscriptID: b.Identity.TranscriptID,
			SnapshotLine: b.LastOrdinal, SnapshotEntry: b.LastEntryID, BeforeLine: b.LastOrdinal + 1,
			Incarnation: historyIncarnation(b.Identity), SnapshotGroups: read.root.Groups}
		if cursor.SnapshotLine != 0 {
			anchor, _, err := read.locate(ctx, b.LastEntryID)
			if err != nil {
				return out, err
			}
			if anchor.Ordinal != b.LastOrdinal {
				return out, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			cursor.SnapshotDigest = anchor.SHA256
			cursor.BeforeGroup = read.root.Groups
		}
		out.coordinate, err = read.coordinate(attachment.ConversationID)
		if err != nil {
			return out, err
		}
		out.pending, err = read.pendingFrames(ctx, frames)
		if err != nil {
			return out, err
		}
	} else if err = read.validateCursor(ctx, cursor, attachment.AttachmentID); err != nil {
		return out, err
	}
	out.base = cursor
	count := cursor.BeforeGroup
	var raw int64
	for i := count - 1; i >= 0; i-- {
		group, err := read.group(ctx, i)
		if err != nil {
			return out, err
		}
		if group.Publisher.Ordinal >= cursor.BeforeLine || group.HiddenAfter > 0 && group.HiddenAfter <= cursor.SnapshotLine {
			continue
		}
		if group.Admission.Ordinal > cursor.SnapshotLine {
			group.Admission = transcriptIndexPosition{}
		}
		if len(out.groups) > 0 && (len(out.groups) >= historyLimit(ctx) || group.bytes() > historySelectBytes-raw) {
			out.next = cursor
			out.next.BeforeLine = out.groups[len(out.groups)-1].position
			out.next.BeforeGroup = i + 1
			break
		}
		body, err := read.loadGroup(ctx, group)
		if err != nil {
			return out, err
		}
		raw += group.bytes()
		body.index = i
		out.groups = append(out.groups, body)
	}
	reverseGroups(out.groups)
	return out, nil
}

func (r *historyIndexRead) pendingFrames(ctx context.Context, frames []seam.ConversationFrame) ([]seam.ConversationFrame, error) {
	var pending []seam.ConversationFrame
	closed := make(map[seam.OpaqueID]bool)
	for _, frame := range frames {
		if frame.SchemaVersion == seam.SchemaHostPromptMetadata || frame.EventKey == "host-sent-keyframe" {
			continue
		}
		terminal, checked := closed[frame.OperationID]
		if !checked {
			report, err := r.pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: string(frame.OperationID), NewestFirst: true},
				func(loc transcriptIndexLocator) (bool, error) {
					terminal = loc.Kind == "result"
					return !terminal, nil
				})
			r.add(report)
			if err != nil {
				return nil, err
			}
			closed[frame.OperationID] = terminal
		}
		if terminal {
			continue
		}
		if frame.EventKey == "result" {
			// Result delivery frames carry a canonical body reference. A
			// frame above the durable cut cannot be hydrated as a full body.
			return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
		}
		if len(pending) == 10000 {
			return nil, journalError(seam.CodeProtocolUnqualified, "hydration_frame_limit", "Pending frame history exceeds the hydration limit; paginated recovery is required.")
		}
		pending = append(pending, frame)
	}
	return pending, nil
}

func historyRefreshRequired() error {
	return journalError(seam.CodeProtocolUnqualified, "history_refresh_required", "Refresh Gormlin to load conversation history in pages.")
}
