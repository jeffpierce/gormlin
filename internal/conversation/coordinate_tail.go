package conversation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// A conversation's coordinate is stated by the two ends of its transcript: the root fact (owner)
// is written with the conversation, at the head of the file, and the head is written with every
// commit, at its end. This is the read of those two ends (coordinate_read.go): the file is never
// parsed and no state is kept in the parse cache, so a coordinate costs a bounded tail read
// however long the conversation is, and one stat once it has been read.

const (
	// coordinateTailBytes is how much of a plain transcript's end the coordinate read starts with;
	// it grows by coordinateTailGrowth until the newest committed turn is in hand.
	coordinateTailBytes  = 64 << 10
	coordinateTailGrowth = 4
)

// readCoordinate is a transcript's committed head and owner from bounded reads: the head lines,
// where the set-once facts are, and the newest lines back until one states the head. A commit
// writes its result line and then the head fact, so the head is at the end of the file; a plain
// file is read from its end and stops there (bytes says how much was read). A compressed archive
// cannot be read from its end, so it is streamed once from its start and the last statement of the
// head it holds answers (coordinate_archive.go; bytes is then the whole transcript decompressed,
// which a new process pays once per archived chat). found false means the file states no head at
// all; the caller reports its conversation missing.
func (f *TranscriptFiles) readCoordinate(conversationID string) (head Head, owner string, bytes int64, source string, found bool, err error) {
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return Head{}, "", 0, "path", false, err
	}
	headLines, headBytes, err := readTranscriptHead(path, conversationID, transcriptID)
	if errors.Is(err, os.ErrNotExist) {
		return Head{}, "", 0, "missing", false, nil
	}
	if err != nil {
		return Head{}, "", headBytes, "head", false, err
	}
	owner, err = ownerOfLines(conversationID, headLines)
	if err != nil {
		return Head{}, "", headBytes, "head", false, err
	}
	if _, statErr := os.Stat(path); statErr == nil {
		head, tailOwner, tailBytes, found, err := f.readCoordinateTail(conversationID, transcriptID, path)
		if owner == "" {
			owner = tailOwner
		}
		return head, owner, headBytes + tailBytes, "head_tail", found, err
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return Head{}, owner, headBytes, "head", false, statErr
	}
	head, tailOwner, tailBytes, found, err := f.readCoordinateArchive(path, conversationID, transcriptID)
	if owner == "" {
		owner = tailOwner
	}
	return head, owner, headBytes + tailBytes, "archive_stream", found, err
}

// readCoordinateTail reads a plain transcript's lines back from its end until one states the head,
// starting with the last coordinateTailBytes and growing until the whole file is in hand. tailOwner
// is the owner those lines name for a transcript written before fact lines existed
// (transcript_fact_lines.go). bytes is how much of the file the answering read took.
func (f *TranscriptFiles) readCoordinateTail(conversationID, transcriptID, path string) (head Head, tailOwner string, bytes int64, found bool, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Head{}, "", 0, false, nil
	}
	if err != nil {
		return Head{}, "", 0, false, err
	}
	size := info.Size()
	for want := int64(coordinateTailBytes); ; want *= coordinateTailGrowth {
		start := size - want
		if start < 0 {
			start = 0
		}
		lines, err := readTranscriptLinesFrom(path, conversationID, transcriptID, start)
		if err != nil {
			return Head{}, "", size - start, false, err
		}
		if head, ok := coordinateOfNewestLines(conversationID, lines, start == 0); ok {
			return head, legacyOwner(lines), size - start, true, nil
		}
		if start == 0 {
			return Head{}, legacyOwner(lines), size, false, nil
		}
	}
}

// readTranscriptLinesFrom reads the whole lines a plain transcript file holds from start to its end,
// decoding each the way the window read decodes its newest lines (transcript_window.go): a line that
// begins before start is not read, and a final line with no newline is left out.
func readTranscriptLinesFrom(path, conversationID, transcriptID string, start int64) ([]transcriptFileLine, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if start > size {
		start = size
	}
	buf := make([]byte, size-start)
	n, err := file.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	buf = buf[:n]
	if start > 0 {
		first := bytes.IndexByte(buf, '\n')
		if first < 0 {
			return nil, nil
		}
		start += int64(first + 1)
		buf = buf[first+1:]
	}
	var lines []transcriptFileLine
	for len(buf) > 0 {
		end := bytes.IndexByte(buf, '\n')
		if end < 0 {
			break // a final line with no newline is a torn append, left out as every tolerant read does
		}
		line, decodeErr := decodeTranscriptLine(buf[:end+1], -int(start)-1, conversationID, transcriptID)
		if decodeErr != nil {
			logUnreadableLine(conversationID, "coordinate", decodeErr)
		} else {
			line.offset = start
			lines = append(lines, line)
		}
		buf = buf[end+1:]
		start += int64(end + 1)
	}
	return lines, nil
}

// legacyOwner is the standing agent a transcript written before fact lines existed names on its
// result lines (result.standing_agent_id), as factFromLines reads the root of such a file. "" when
// none of the lines names one.
func legacyOwner(lines []transcriptFileLine) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Kind != "result" {
			continue
		}
		var facts resultLineFacts
		if json.Unmarshal(lines[i].Result, &facts) == nil && facts.StandingAgentID != "" {
			return facts.StandingAgentID
		}
	}
	return ""
}

// ownerOfLines is the standing agent the root fact of these lines names, as readStateFact decodes
// the last root line. A malformed root fact is the decode error it is, not a missing conversation.
func ownerOfLines(conversationID string, lines []transcriptFileLine) (string, error) {
	last := -1
	for i, line := range lines {
		if line.Kind == factKinds && line.Fact == factRoot {
			last = i
		}
	}
	if last < 0 {
		return "", nil
	}
	var root ConversationRoot
	if err := json.Unmarshal(lines[last].Value, &root); err != nil {
		return "", fmt.Errorf("decode conversation fact %q for %s: %w", factRoot, conversationID, err)
	}
	return root.StandingAgentID, nil
}
