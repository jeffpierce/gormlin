package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// History pages are read from the end of the transcript backward, a chunk at
// a time, the way the read window is (transcript_window.go): never the whole
// file. A page's older cursor is the byte offset of the line that published
// its oldest group, and the next page reads the lines before that offset. The
// file is only appended to, so an offset stays good for as long as the file
// exists.

// historyChunkBytes is how much of the file one backward step reads.
const historyChunkBytes = 1 << 20

// historyChunk is what a backward read collected.
type historyChunk struct {
	state   *transcriptFileState // the lines read, in file order
	atStart bool                 // the read reached the file's first line
	size    int64                // the file's size (decompressed bytes read, for a compressed file)
	read    int64                // bytes read
	lines   int                  // lines decoded
}

// readHistoryChunk reads the lines that start before `before` (from the end
// when before is 0), newest first, historyChunkBytes at a time. After each
// step enough is asked with the lines read so far in file order; the read
// stops when it says so or at the file's first line. A missing transcript gives an empty chunk.
func (f *TranscriptFiles) readHistoryChunk(ctx context.Context, conversationID string, before int64, enough func(chunk historyChunk) bool) (historyChunk, error) {
	out := historyChunk{state: newWindowState(nil)}
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return out, err
	}
	file, err := openTranscriptBody(path)
	if errors.Is(err, os.ErrNotExist) {
		out.atStart = true
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer file.Close()
	out.size = file.size
	cursor := file.backward(before)
	out.atStart = cursor.pos == 0
	var newest []transcriptFileLine
	var stats transcriptScanStats
	decode := func(raw []byte, off int64) bool {
		if len(bytes.TrimSpace(raw)) == 0 {
			return true
		}
		line, decodeErr := decodeTranscriptLine(raw, -int(off)-1, conversationID, transcriptID)
		if decodeErr != nil {
			logUnreadableLine(conversationID, "history", decodeErr)
			return true
		}
		line.offset = off
		newest = append(newest, line)
		out.lines++
		return true
	}
	for cursor.pos > 0 {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		_, err := cursor.step(historyChunkBytes, &stats, decode)
		out.read = stats.bytes
		if err != nil {
			return out, err
		}
		out.atStart = cursor.pos == 0
		out.state = newWindowState(newest)
		if enough(out) {
			break
		}
	}
	return out, nil
}

func newWindowState(newest []transcriptFileLine) *transcriptFileState {
	state := &transcriptFileState{byID: make(map[string]transcriptFileLine, len(newest)), ordered: make([]transcriptFileLine, 0, len(newest))}
	for n := len(newest) - 1; n >= 0; n-- {
		line := newest[n]
		if _, seen := state.byID[line.EntryID]; seen {
			continue
		}
		state.byID[line.EntryID] = line
		state.ordered = append(state.ordered, line)
	}
	return state
}

// historyGroupsOf selects up to limit groups published before line
// beforeLine (1-based, exclusive) of a chunk's state, oldest first. atEnd
// says the chunk reaches the end of the file; stopOp is the operation of the
// line it stops before (selectHistoryGroups).
func historyGroupsOf(ctx context.Context, conversationID string, state *transcriptFileState, beforeLine, limit int, atEnd bool, stopOp string) ([]historyGroup, error) {
	state.committed, state.summary = nil, nil
	return selectHistoryGroups(ctx, state.ordered, state.committedOf(conversationID), state.summaryOf(), beforeLine, limit, atEnd, stopOp)
}

// readHistoryPage reads the groups of one page: up to limit groups published
// before the byte offset before (the newest when before is 0). It reads back
// until it has one group more than the page, or historySelectBytes and a whole
// group, or the file start. older is the next page's cursor, 0 when nothing
// is older. stopOp is the operation of the line at before (historyCursor).
func (f *TranscriptFiles) readHistoryPage(ctx context.Context, conversationID string, before int64, stopOp string, limit int) ([]historyGroup, int64, historyReadStats, error) {
	began := time.Now()
	var groups []historyGroup
	var selectErr error
	chunk, err := f.readHistoryChunk(ctx, conversationID, before, func(chunk historyChunk) bool {
		groups, selectErr = historyGroupsOf(ctx, conversationID, chunk.state, len(chunk.state.ordered)+1, limit+1, before <= 0, stopOp)
		return selectErr != nil || len(groups) > limit || chunk.read >= historySelectBytes && len(wholeGroups(groups, chunk.atStart)) > 0
	})
	stats := historyReadStats{source: "chunk", fileBytes: chunk.size, decodedLines: chunk.lines, decodedBytes: chunk.read}
	if err == nil {
		err = selectErr
	}
	if err != nil {
		return nil, 0, stats, err
	}
	// An explicit request for this page is also the backfill for old Discord
	// records between the context floor and the first page. Use the lines
	// already in hand without reading any other part of the conversation.
	if !f.quiet {
		noteDiscordDeliveredLines(conversationID, chunk.state)
	}
	// The group past the page only says an older page exists; a group whose
	// messages begin before the chunk is read whole by the next page.
	var older int64
	if len(groups) > limit {
		groups = groups[1:]
		older = groups[0].line.offset
	} else if !chunk.atStart {
		groups = wholeGroups(groups, false)
		if len(groups) > 0 {
			older = groups[0].line.offset
		}
	}
	stats.ms = time.Since(began).Milliseconds()
	logHistoryChunk(conversationID, before, chunk, len(groups), older, stats.ms)
	return groups, older, stats, nil
}

// readHistoryEntryGroup finds the group published by the result line with
// this entry id, reading back from the end until the line and the group
// before it are in hand.
func (f *TranscriptFiles) readHistoryEntryGroup(ctx context.Context, conversationID, entryID string) (historyGroup, historyReadStats, error) {
	began := time.Now()
	var group historyGroup
	var found bool
	var selectErr error
	chunk, err := f.readHistoryChunk(ctx, conversationID, 0, func(chunk historyChunk) bool {
		line, ok := chunk.state.byID[entryID]
		if !ok {
			return false
		}
		position := 0
		for i := len(chunk.state.ordered) - 1; i >= 0; i-- {
			if chunk.state.ordered[i].EntryID == line.EntryID {
				position = i + 1
				break
			}
		}
		groups, err := historyGroupsOf(ctx, conversationID, chunk.state, position+1, 2, true, "")
		if err != nil {
			selectErr = err
			return true
		}
		if n := len(groups); n > 0 && groups[n-1].line.EntryID == entryID {
			group, found = groups[n-1], true
		}
		return len(groups) == 2 || chunk.atStart
	})
	stats := historyReadStats{source: "chunk", fileBytes: chunk.size, decodedLines: chunk.lines, decodedBytes: chunk.read, ms: time.Since(began).Milliseconds()}
	if err == nil {
		err = selectErr
	}
	if err != nil {
		return group, stats, err
	}
	if !found {
		return group, stats, historyEntryMissing()
	}
	return group, stats, nil
}

// wholeGroups is groups (oldest first) without the oldest when the read did
// not reach the file start and that group is a result line that committed a
// message pair the chunk does not hold: its messages are older than the chunk.
func wholeGroups(groups []historyGroup, atStart bool) []historyGroup {
	if atStart || len(groups) == 0 {
		return groups
	}
	oldest := groups[0]
	if oldest.pair[0].Message != nil || oldest.line.Kind != "result" {
		return groups
	}
	var r commitCoordinates
	if json.Unmarshal(oldest.line.Result, &r) == nil && r.HeadID != "" {
		return groups[1:]
	}
	return groups
}

func logHistoryChunk(conversationID string, before int64, chunk historyChunk, groups int, older, ms int64) {
	slog.Default().Debug("conversation history chunk read", "module", string(seam.ModuleConversation), "conversation_id", conversationID,
		"before_byte", before, "file_bytes", chunk.size, "bytes_read", chunk.read, "lines_decoded", chunk.lines,
		"reached_file_start", chunk.atStart, "groups", groups, "older_byte", older, "elapsed_ms", ms)
}
