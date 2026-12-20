package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const conversationHistoryLimit = 20

// A group is addressed by the durable line that published it. Prepared
// message bodies are never page boundaries.
type historyGroup struct {
	line      transcriptFileLine
	pair      [2]transcriptFileLine
	admission transcriptFileLine
	position  int // the 1-based line that published the group, for an older cursor
}

type historySnapshot struct {
	coordinate   seam.ConversationCoordinate
	groups       []historyGroup
	pending      []seam.ConversationFrame
	transcriptID string
	// older is the byte offset the next older page reads before; 0 when
	// nothing is older.
	older  int64
	legacy bool          // the whole read window, as an older phone reads it: no cap, no shortening
	full   bool          // one group read back to expand it: no cap
	whole  seam.OpaqueID // with full, the one tool call to keep whole; empty keeps every one
	read   historyReadStats
}

// captureHistory reads one page of a conversation's history. The first page
// (an empty cursor) also says where the conversation is (its head) and which
// live frames are not in the saved history yet; both come from the read
// window every other reader uses. The page's groups are read from the end of
// the file back (transcript_history_chunk.go), so no page reads the whole
// file. The file is only appended to, so the pages are read without the
// conversation's lock; only the read window is read under it.
func (f *TranscriptFiles) captureHistory(ctx context.Context, attachment seam.ConversationAttachment, cursor historyCursor, frames []seam.ConversationFrame, legacy bool) (historySnapshot, error) {
	out := historySnapshot{legacy: legacy}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	conversationID := string(attachment.ConversationID)
	began := time.Now()
	_, transcriptID, err := f.path(conversationID)
	if err != nil {
		return out, err
	}
	out.transcriptID = transcriptID
	if cursor.TranscriptID != "" && cursor.TranscriptID != transcriptID {
		return out, historyCursorStale()
	}
	if cursor.TranscriptID == "" {
		if done, err := f.firstHistoryWindow(ctx, attachment, frames, &out, began); done || err != nil {
			return out, err
		}
	}
	out.groups, out.older, out.read, err = f.readHistoryPage(ctx, conversationID, cursor.BeforeByte, cursor.Operation, historyLimit(ctx))
	out.read.ms = time.Since(began).Milliseconds()
	return out, err
}

// firstHistoryWindow is what the first page says from the read window: the
// conversation's head and the live frames not in its saved history yet. A
// legacy read (an older phone) takes its groups from the window too; done
// says the snapshot is complete.
func (f *TranscriptFiles) firstHistoryWindow(ctx context.Context, attachment seam.ConversationAttachment, frames []seam.ConversationFrame, out *historySnapshot, began time.Time) (done bool, err error) {
	conversationID := string(attachment.ConversationID)
	defer f.lockConv(conversationID, "history_snapshot")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return true, err
	}
	fold := state.committedOf(conversationID)
	if len(fold.p.heads) == 0 {
		return true, &NotFoundError{ConversationID: conversationID}
	}
	summary := state.summaryOf()
	var root ConversationRoot
	if _, err := readFoldedFact(conversationID, state, factRoot, &root); err != nil {
		return true, err
	}
	head := fold.p.heads[len(fold.p.heads)-1]
	out.coordinate = seam.ConversationCoordinate{ConversationID: attachment.ConversationID, StandingAgentID: seam.OpaqueID(root.StandingAgentID),
		HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation)}
	if out.pending, err = historyPendingFrames(frames, fold, summary, out.legacy, state.beforeWindow); err != nil {
		return true, err
	}
	if !out.legacy {
		return false, nil
	}
	out.groups, err = selectHistoryGroups(ctx, state.ordered, fold, summary, len(state.ordered)+1, len(state.ordered)+1, true, "")
	out.read = historyReadStats{source: "window", decodedLines: len(state.ordered), ms: time.Since(began).Milliseconds()}
	return true, err
}

// selectHistoryGroups takes up to limit groups published before line
// beforeLine (1-based, exclusive), newest first, and gives them oldest first.
// The pair positions come from the committed fold and the admission lookup
// uses the same lines. A turn with no result line is shown as cut off only
// where its result would be seen: atEnd (the lines reach the end of the file),
// a later turn's admission follows it, or the lines stop before a line of
// another operation, stopOp (an older page's cursor line: the turns of a
// conversation run one at a time, so only that line's own turn can have its
// result past it).
func selectHistoryGroups(ctx context.Context, lines []transcriptFileLine, fold *committedFold, summary *summaryFold, beforeLine, limit int, atEnd bool, stopOp string) ([]historyGroup, error) {
	groups := make([]historyGroup, 0, min(limit, 64))
	pair := sort.SearchInts(fold.pairLines, beforeLine) - 1
	latestAdmission := -1
	for _, index := range summary.admissionLine {
		latestAdmission = max(latestAdmission, index)
	}
	for position := beforeLine - 1; position >= 1 && len(groups) < limit; position-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line := lines[position-1]
		group := historyGroup{line: line, position: position}
		switch {
		case pair >= 0 && fold.pairLines[pair] == position:
			group.pair = [2]transcriptFileLine{fold.p.lines[2*pair], fold.p.lines[2*pair+1]}
			pair--
		case line.Kind == "result":
			if fold.pairByOp[line.OperationID] > 0 {
				continue // its pair is the operator row
			}
			var outcome struct {
				Outcome seam.Outcome `json:"outcome"`
			}
			if err := json.Unmarshal(line.Result, &outcome); err != nil {
				return nil, fmt.Errorf("decode saved outcome %s: %w", line.EntryID, err)
			}
			if outcome.Outcome == seam.OutcomeCompleted {
				continue // A completed result without a pair has no operator row.
			}
			if index, found := summary.admissionLine[line.OperationID]; found {
				group.admission = lines[index]
			}
		case cutOffAdmission(line, position-1, summary, atEnd || position-1 < latestAdmission || (stopOp != "" && line.OperationID != stopOp)):
			// No result line followed this turn: it is shown as interrupted.
			result, err := cutOffResultLine(fold.conversationID, line)
			if err != nil {
				continue
			}
			group.line, group.admission = result, line
		default:
			continue
		}
		groups = append(groups, group)
	}
	slices.Reverse(groups)
	return groups, nil
}

func historyPendingFrames(frames []seam.ConversationFrame, fold *committedFold, summary *summaryFold, legacy, beforeWindow bool) ([]seam.ConversationFrame, error) {
	// The journal spans this process, not just the latest context window.
	// A result is published only after its durable line (journal_terminal.go).
	// If the window has neither admission nor result, the whole settled turn
	// belongs to older history. Exclude its earlier frames too, not just the
	// result: replaying the admission alone would resurrect a finished turn.
	var older map[seam.OpaqueID]bool
	if beforeWindow {
		older = make(map[seam.OpaqueID]bool)
		for _, frame := range frames {
			if frame.EventKey != "result" {
				continue
			}
			op := string(frame.OperationID)
			if _, admitted := summary.admissionLine[op]; !admitted && !summary.closed[op] {
				older[frame.OperationID] = true
			}
		}
	}
	var pending []seam.ConversationFrame
	for _, frame := range frames {
		if older[frame.OperationID] {
			continue
		}
		operation := string(frame.OperationID)
		published := fold.pairByOp[operation]
		if published > 0 && !legacyPartialEvidence(legacy, frame, fold, published) {
			continue
		}
		if !legacy && summary.closed[operation] {
			continue // Its durable outcome belongs to history, including older pages.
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

// Older v1 clients use the in-process terminal frame to enrich a committed
// partial. The pair already supplies the accepted input and partial response.
func legacyPartialEvidence(legacy bool, frame seam.ConversationFrame, fold *committedFold, published int) bool {
	if !legacy || (frame.EventKey != "result" && frame.EventKey != "error") {
		return false
	}
	pair := sort.SearchInts(fold.pairLines, published)
	outcome := fold.p.lines[2*pair+1].Message.Outcome
	return outcome != "" && outcome != seam.OutcomeCompleted
}
