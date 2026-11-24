package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const conversationHistoryLimit = 20

// A group is addressed by the durable line that published it. Prepared
// message bodies are never page boundaries.
type historyGroup struct {
	line      transcriptFileLine
	pair      [2]transcriptFileLine
	admission transcriptFileLine
}

type historySnapshot struct {
	coordinate seam.ConversationCoordinate
	groups     []historyGroup
	next       historyCursor
	pending    []seam.ConversationFrame
}

// captureHistory pins an append-only transcript prefix and takes references to
// its selected immutable bodies. Convert and encode their payloads after
// releasing this transcript's lock.
func (f *TranscriptFiles) captureHistory(ctx context.Context, attachment seam.ConversationAttachment, cursor historyCursor, frames []seam.ConversationFrame, legacy bool) (historySnapshot, error) {
	var out historySnapshot
	if err := ctx.Err(); err != nil {
		return out, err
	}
	conversationID := string(attachment.ConversationID)
	defer f.lockConv(conversationID, "history_snapshot")()
	state, _, transcriptID, err := f.state(conversationID)
	if err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	first := cursor.TranscriptID == ""
	if first {
		cursor = newHistoryCursor(attachment.AttachmentID, transcriptID, state.ordered)
	} else if !cursor.matches(attachment.AttachmentID, transcriptID, state.ordered) {
		return out, historyCursorStale()
	}

	fold := state.committedOf(conversationID)
	if fold.err != nil {
		return out, fold.err
	}
	if len(fold.p.heads) == 0 {
		return out, &NotFoundError{ConversationID: conversationID}
	}
	summary := state.summaryOf()
	if first {
		var root ConversationRoot
		if _, err := readFoldedFact(conversationID, state, factRoot, &root); err != nil {
			return out, err
		}
		head := fold.p.heads[len(fold.p.heads)-1]
		out.coordinate = seam.ConversationCoordinate{ConversationID: attachment.ConversationID, StandingAgentID: seam.OpaqueID(root.StandingAgentID),
			HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation)}
		out.pending, err = historyPendingFrames(frames, fold, summary, legacy)
		if err != nil {
			return out, err
		}
	}
	out.groups, out.next, err = selectHistoryGroups(ctx, state.ordered, fold, summary, cursor, legacy)
	return out, err
}

// Scan backwards from an exclusive line offset. The pair positions come
// from the committed fold and the admission lookup uses the same prefix.
func selectHistoryGroups(ctx context.Context, lines []transcriptFileLine, fold *committedFold, summary *summaryFold, cursor historyCursor, legacy bool) ([]historyGroup, historyCursor, error) {
	groups := make([]historyGroup, 0, conversationHistoryLimit)
	pair := sort.SearchInts(fold.pairLines, cursor.BeforeLine) - 1
	var next historyCursor
	for position := cursor.BeforeLine - 1; position >= 1; position-- {
		if err := ctx.Err(); err != nil {
			return nil, historyCursor{}, err
		}
		line := lines[position-1]
		group := historyGroup{line: line}
		switch {
		case pair >= 0 && fold.pairLines[pair] == position:
			group.pair = [2]transcriptFileLine{fold.p.lines[2*pair], fold.p.lines[2*pair+1]}
			pair--
		case line.Kind == "result":
			if published := fold.pairByOp[line.OperationID]; published > 0 && published <= cursor.SnapshotLine {
				continue
			}
			var outcome struct {
				Outcome seam.Outcome `json:"outcome"`
			}
			if err := json.Unmarshal(line.Result, &outcome); err != nil {
				return nil, historyCursor{}, fmt.Errorf("decode saved outcome %s: %w", line.EntryID, err)
			}
			if outcome.Outcome == seam.OutcomeCompleted {
				continue // A completed result without a pair has no operator row.
			}
			if index, found := summary.admissionLine[line.OperationID]; found && index < cursor.SnapshotLine {
				group.admission = lines[index]
			}
		default:
			continue
		}
		if !legacy && len(groups) == conversationHistoryLimit {
			next = cursor
			break
		}
		groups = append(groups, group)
		cursor.BeforeLine = position
	}
	slices.Reverse(groups)
	return groups, next, nil
}

func historyPendingFrames(frames []seam.ConversationFrame, fold *committedFold, summary *summaryFold, legacy bool) ([]seam.ConversationFrame, error) {
	var pending []seam.ConversationFrame
	for _, frame := range frames {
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
