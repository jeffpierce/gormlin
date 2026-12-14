package conversation

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
)

// A compressed archived transcript cannot be read from its end (a gzip member is a stream), so its
// coordinate is found by streaming it once: the owner and the newest statement of the head are all
// that is kept. The last of the head fact and the result line wins, and a result at the same
// generation outranks the head fact written after it, exactly as transcript_committed_fold.go folds
// them for a read window.

// readCoordinateArchive streams a compressed archived transcript once, keeping no line. tailOwner is
// the owner its result lines name for a transcript written before fact lines existed. bytes is the
// whole transcript decompressed: a new process pays this once per archived chat, then one stat
// (heldCoordinate).
func (f *TranscriptFiles) readCoordinateArchive(path, conversationID, transcriptID string) (Head, string, int64, bool, error) {
	file, compressed, err := openTranscriptStream(path)
	if errors.Is(err, os.ErrNotExist) {
		return Head{}, "", 0, false, nil
	}
	if err != nil {
		return Head{}, "", 0, false, err
	}
	if !compressed {
		// an uncompressed file appeared after the caller looked: read it from its end
		_ = file.Close()
		return f.readCoordinateTail(conversationID, transcriptID, path)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 256<<10)
	var (
		factLineGeneration  int64 = -1
		factLineHead        Head
		resultGeneration    int64 = -1
		resultHead          Head
		assistantGeneration int64
		assistantMessageID  string
		resultOwner         string
		bytes               int64
		lineNumber          int
	)
	for {
		raw, readErr := reader.ReadBytes('\n')
		bytes += int64(len(raw))
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			lineNumber++
			line, decodeErr := decodeTranscriptLine(raw, lineNumber, conversationID, transcriptID)
			switch {
			case decodeErr != nil:
				logUnreadableLine(conversationID, "archive_stream", decodeErr)
			case line.Kind == factKinds && line.Fact == factHead:
				var stated Head
				if json.Unmarshal(line.Value, &stated) == nil && stated.HeadID != "" && stated.Generation >= factLineGeneration {
					if stated.ConversationID == "" {
						stated.ConversationID = conversationID
					}
					factLineGeneration, factLineHead = stated.Generation, stated
				}
			case line.Kind == "result":
				var r commitCoordinates
				if json.Unmarshal(line.Result, &r) != nil {
					continue
				}
				var facts resultLineFacts
				if json.Unmarshal(line.Result, &facts) == nil && facts.StandingAgentID != "" {
					resultOwner = facts.StandingAgentID
				}
				generation := int64(0)
				if r.Generation != nil {
					generation = *r.Generation
				}
				if generation == 0 {
					generation = line.ConversationGeneration
				}
				if generation == 0 {
					generation = assistantGeneration
					if r.MessageID == "" {
						r.MessageID = assistantMessageID
					}
				}
				if r.HeadID != "" && generation >= resultGeneration {
					resultGeneration, resultHead = generation, makeHead(conversationID, r.HeadID, generation, r.MessageID, line.At)
				}
			case line.Kind == "message" && line.Role == "assistant" && line.Message != nil:
				if line.ConversationGeneration > 0 {
					assistantGeneration = line.ConversationGeneration
				}
				assistantMessageID = line.Message.MessageID
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return Head{}, resultOwner, bytes, false, readErr
		}
	}
	switch {
	case resultGeneration >= 0 && resultGeneration >= factLineGeneration:
		return resultHead, resultOwner, bytes, true, nil
	case factLineGeneration >= 0:
		return factLineHead, resultOwner, bytes, true, nil
	}
	return Head{}, resultOwner, bytes, false, nil
}

// coordinateOfNewestLines is the head these lines state, read from their end: the head fact a commit
// appends, or the result line it writes before it. A head fact of generation 0 is the file's
// creation head, so it answers only when the whole file was read; in a longer file it would be a
// head the turns after it have moved past.
func coordinateOfNewestLines(conversationID string, lines []transcriptFileLine, wholeFile bool) (Head, bool) {
	var best Head
	bestGeneration := int64(-1)
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		var candidate Head
		var ok bool
		switch {
		case line.Kind == factKinds && line.Fact == factHead:
			candidate, ok = headFactOf(conversationID, line)
		case line.Kind == "result":
			candidate, ok = resultLineHead(conversationID, lines[:i+1], line, wholeFile)
		}
		if !ok || (candidate.Generation == 0 && !wholeFile) {
			continue
		}
		// The newest line at the greatest generation: a result at the same generation as the head
		// fact written after it is newer in the file and wins, as committedFold keeps it.
		if candidate.Generation > bestGeneration {
			best, bestGeneration = candidate, candidate.Generation
		}
	}
	return best, bestGeneration >= 0
}

// headFactOf is the head a head fact line states, with the conversation it belongs to named.
func headFactOf(conversationID string, line transcriptFileLine) (Head, bool) {
	var head Head
	if json.Unmarshal(line.Value, &head) != nil || head.HeadID == "" || head.Generation < 0 {
		return Head{}, false
	}
	if head.ConversationID == "" {
		head.ConversationID = conversationID
	}
	return head, true
}

// resultLineHead is the head a result line names: the generation on its own line, else the one its
// assistant message states (an older writer left the generation on the message line), else - when
// the whole file was read - the 0 such a line states. ok is false while the lines read cannot say.
func resultLineHead(conversationID string, lines []transcriptFileLine, line transcriptFileLine, wholeFile bool) (Head, bool) {
	var r commitCoordinates
	if json.Unmarshal(line.Result, &r) != nil || r.HeadID == "" {
		return Head{}, false
	}
	generation := int64(0)
	if r.Generation != nil {
		generation = *r.Generation
	}
	if generation == 0 {
		generation = line.ConversationGeneration
	}
	if generation == 0 {
		if message, ok := assistantOfOperation(lines, line.OperationID); ok {
			generation, r.MessageID = message.ConversationGeneration, message.Message.MessageID
		}
	}
	if generation < 0 {
		return Head{}, false
	}
	if generation == 0 && !wholeFile {
		return Head{}, false
	}
	return makeHead(conversationID, r.HeadID, generation, r.MessageID, line.At), true
}

// assistantOfOperation is the newest assistant message line of operation (any assistant line when
// the line names no operation) that states a generation.
func assistantOfOperation(lines []transcriptFileLine, operation string) (transcriptFileLine, bool) {
	newest, found := transcriptFileLine{}, false
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if line.Kind != "message" || line.Role != "assistant" || line.Message == nil || line.ConversationGeneration <= 0 {
			continue
		}
		if operation == "" || line.OperationID == operation {
			return line, true
		}
		if !found {
			newest, found = line, true
		}
	}
	return newest, found
}
