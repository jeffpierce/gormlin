package conversation

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// A line index is one sequential pass over a plain transcript file that keeps,
// for each complete line, where it is and what its leading bytes say about it
// (its envelope: entry, kind, operation, role, generation; for a message also
// its id). Nothing else is parsed, so a 36 MB transcript costs the time to read
// it, not the time to decode every tool result in it. The history reader then
// decodes only the lines of the groups it serves (transcript_history_tail.go).
//
// The index answers only what the envelopes can answer. Whatever it cannot
// answer exactly, it declines (a reason string), and the caller parses the file
// the ordinary way and says why.

const (
	// envPrefixBytes is how much of a line's start is read to find its envelope:
	// the fixed fields precede the message or result body in every line.
	envPrefixBytes = 2048
	// indexMaxLines bounds the index's memory; a transcript with more lines is parsed.
	indexMaxLines = 500_000
)

type lineEnv struct {
	off, size int64 // where the line starts and its length without the newline
	entryID   string
	kind      string
	op        string // the operation, from the envelope or else the message
	role      string
	fact      string
	messageID string
	gen       int64
}

type lineIndex struct {
	lines []lineEnv
	end   int64 // bytes through the last complete line
	// Positions are 1-based line numbers, as the history cursor counts them.
	byEntry    map[string]int
	assistants map[string][]int // operation -> assistant message lines
	users      map[int64][]int  // generation -> user message lines
	admission  map[string]int   // operation -> its first admission line
	result     map[string]int   // operation -> its result line
	lastFact   map[string]int
	// headPublisher is the last head fact line that states a generation no
	// earlier result committed: such a line publishes a pair itself, which the
	// index does not model, so a read that reaches it is declined.
	headPublisher int
}

func (ix *lineIndex) env(pos int) lineEnv { return ix.lines[pos-1] }

// buildLineIndex reads file once from its start. decline is non-empty when the
// file cannot be indexed exactly; err is a read failure.
func buildLineIndex(file *os.File, conversationID, transcriptID string) (ix *lineIndex, decline string, err error) {
	ix = &lineIndex{byEntry: map[string]int{}, assistants: map[string][]int{}, users: map[int64][]int{},
		admission: map[string]int{}, result: map[string]int{}, lastFact: map[string]int{}}
	reader := bufio.NewReaderSize(file, 1<<20)
	var offset, maxResultGen int64
	for {
		slice, readErr := reader.ReadSlice('\n')
		if len(slice) == 0 && readErr != nil {
			break
		}
		start := offset
		prefix := slice
		if len(prefix) > envPrefixBytes {
			prefix = prefix[:envPrefixBytes]
		}
		env, ok := parseLineEnv(prefix, conversationID, transcriptID)
		headGen, headOK := int64(0), true
		if ok && env.kind == factKinds && env.fact == factHead {
			headGen, headOK = headFactGeneration(slice, readErr == nil)
		}
		total := int64(len(slice))
		for errors.Is(readErr, bufio.ErrBufferFull) {
			slice, readErr = reader.ReadSlice('\n')
			total += int64(len(slice))
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break // a torn final line is not a line, as in the whole-file load
			}
			return nil, "", fmt.Errorf("read conversation transcript %q: %w", transcriptID, readErr)
		}
		offset += total
		pos := len(ix.lines) + 1
		switch {
		case total == 1:
			return nil, "blank_line", nil
		case !ok:
			return nil, fmt.Sprintf("unreadable_envelope_line_%d", pos), nil
		case !headOK:
			return nil, fmt.Sprintf("unreadable_head_fact_line_%d", pos), nil
		case pos > indexMaxLines:
			return nil, "too_many_lines", nil
		}
		if _, repeated := ix.byEntry[env.entryID]; repeated {
			return nil, "repeated_entry", nil
		}
		env.off, env.size = start, total-1
		ix.lines = append(ix.lines, env)
		ix.byEntry[env.entryID] = pos
		switch env.kind {
		case "message":
			if env.role == "assistant" {
				ix.assistants[env.op] = append(ix.assistants[env.op], pos)
			} else {
				ix.users[env.gen] = append(ix.users[env.gen], pos)
			}
		case "admission":
			if _, seen := ix.admission[env.op]; !seen {
				ix.admission[env.op] = pos
			}
		case "result":
			if _, repeated := ix.result[env.op]; repeated {
				return nil, "repeated_result", nil
			}
			ix.result[env.op] = pos
			maxResultGen = max(maxResultGen, env.gen)
		case factKinds:
			ix.lastFact[env.fact] = pos
			if env.fact == factHead && headGen > maxResultGen {
				ix.headPublisher = pos
			}
		}
	}
	ix.end = offset
	return ix, "", nil
}

// headFactGeneration reads a whole head fact line (they are small).
func headFactGeneration(raw []byte, whole bool) (int64, bool) {
	if !whole {
		return 0, false
	}
	var line transcriptFileLine
	var head Head
	if json.Unmarshal(bytes.TrimSuffix(raw, []byte{'\n'}), &line) != nil || json.Unmarshal(line.Value, &head) != nil {
		return 0, false
	}
	return head.Generation, true
}
