// ported from gormlin-app internal/mcp/server/keyframe.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split across keyframe_parse_claude.go,
// keyframe_parse_codex.go and keyframe_format.go for the 300-line bound
// (the quarry file is 436 lines); this part carries the shared
// TranscriptKeyframe type, the bounded-tail dispatcher, and the Claude Code
// dialect parser. All three parts carry this same header.
// divergences: none in this part; W-native package name (toolface, not
// server) and the version-stamp source in keyframe_format.go (see that
// file's own divergence note).
package toolface

// keyframe_parse_claude.go extracts session-state keyframes from
// agent-harness transcript files.
//
// Claude Code records the fields on assistant lines. Codex records them
// across session_meta, turn_context, token_count, and task_complete lines.
// Both formats were verified against live transcripts rather than inferred
// from configuration: Claude Code 2.1.220 on 2026-07-27 and Codex Desktop
// 0.146.0-alpha.9.2 on 2026-07-31 (quarry recon).
//
// Transcripts grow to multiple MB; read a bounded tail and scan backward
// instead of parsing a whole marathon transcript for every prompt.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

const keyframeTailBytes = 1 << 20

// TranscriptKeyframe is the last observed model-turn state.
type TranscriptKeyframe struct {
	Harness        string
	HarnessVersion string
	Model          string
	Effort         string
	ContextTokens  int
	OutputTokens   int
	LastAssistant  time.Time
	GitBranch      string

	// OutputMeasured reports whether OutputTokens is a COMPLETE, attributable
	// turn total. False — with OutputTokens zeroed so no consumer can read a
	// partial number — when the turn's boundary fell outside the scanned
	// tail, when a claude line lacked a dedupe id, or when a codex capture
	// carried no cumulative totals. A MONITOR IS ACCURATE OR IT FAILS LOUDLY
	// (operator ruling, quarry 2026-08-04): the unmeasured state renders as
	// explicitly unmeasured, never as zero and never as the nearest
	// available wrong number.
	OutputMeasured bool
}

type claudeTranscriptLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Effort      string `json:"effort"`
	GitBranch   string `json:"gitBranch"`
	Version     string `json:"version"`
	// ToolUseResult is present on "user" lines that are TOOL RESULTS rather
	// than the operator speaking. Its absence is what marks a real user
	// prompt — the turn boundary the output sum walks back to.
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	Message       struct {
		// ID is the API message id. One message spans several transcript
		// lines (one per content block), every one repeating the same usage
		// block — so it is the dedupe key that stops a three-block message
		// from being counted three times.
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			OutputTokens             int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// ParseTranscriptKeyframe scans path for either supported transcript
// dialect. Missing files and transcripts without usable state return nil
// without error; keyframes are best-effort and must never block a user
// prompt.
func ParseTranscriptKeyframe(path string) (*TranscriptKeyframe, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("keyframe: open transcript: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("keyframe: stat transcript: %w", err)
	}
	readFrom := int64(0)
	if info.Size() > keyframeTailBytes {
		readFrom = info.Size() - keyframeTailBytes
	}
	if _, err := f.Seek(readFrom, io.SeekStart); err != nil {
		return nil, fmt.Errorf("keyframe: seek transcript tail: %w", err)
	}
	tail, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("keyframe: read transcript tail: %w", err)
	}
	lines := bytes.Split(tail, []byte("\n"))

	// A truncated tail can cut a turn in half. Both parsers are told, so a
	// sum whose boundary was never seen reports unmeasured instead of a
	// silent undercount.
	truncated := readFrom > 0

	if kf := parseClaudeKeyframe(lines, truncated); kf != nil {
		return kf, nil
	}
	return parseCodexKeyframe(lines, truncated), nil
}

// parseClaudeKeyframe reads the LAST TURN's state from the transcript tail.
//
// POSITION AND TOTAL COME FROM DIFFERENT SCOPES, deliberately (quarry,
// 2026-08-04):
//
//	ContextTokens — the LAST assistant message's input+cache: the prompt as
//	  the model last saw it. One call's number IS the position; summing
//	  calls here is the claudecli gauge bug (57135b3).
//	OutputTokens — the SUM over every UNIQUE API message since the last real
//	  user prompt. A turn with tool calls is several API messages, and the
//	  final one is usually the short closing text after results —
//	  reporting it alone told the agent "+127 out last turn" on a
//	  4,800-token turn, and "+0" when a turn ended on an empty tail. One
//	  call's number is NOT the total.
//
// Messages dedupe by message id because one message spans one transcript
// line per content block, each repeating the same usage. The walk stops at
// the first "user" line that is not a tool result — the operator actually
// speaking — or at the tail window's edge, where the sum is honestly
// partial (keyframes are best-effort by contract).
func parseClaudeKeyframe(lines [][]byte, truncated bool) *TranscriptKeyframe {
	var kf *TranscriptKeyframe
	counted := make(map[string]bool)
	var boundaryFound, sawUnattributable bool

	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		isAssistant := bytes.Contains(line, []byte(`"assistant"`))
		isUser := bytes.Contains(line, []byte(`"user"`))
		if !isAssistant && !isUser {
			continue
		}
		var tl claudeTranscriptLine
		if err := json.Unmarshal(line, &tl); err != nil {
			continue
		}

		// The turn boundary: the operator speaking, not a tool result coming
		// back. Only meaningful once the newest assistant line has been
		// seen — a trailing user prompt with no reply yet belongs to the
		// NEXT turn.
		if tl.Type == "user" && len(tl.ToolUseResult) == 0 && kf != nil {
			boundaryFound = true
			break
		}

		if tl.Type != "assistant" || tl.IsSidechain || tl.Message.Model == "" {
			continue
		}
		u := tl.Message.Usage

		if kf == nil {
			// Newest assistant line: everything single-valued latches here,
			// including the position — the last call's own prompt size.
			kf = &TranscriptKeyframe{
				Harness:        "Claude Code",
				HarnessVersion: tl.Version,
				Model:          tl.Message.Model,
				Effort:         tl.Effort,
				ContextTokens:  u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens,
				GitBranch:      tl.GitBranch,
			}
			if ts, err := time.Parse(time.RFC3339, tl.Timestamp); err == nil {
				kf.LastAssistant = ts
			}
		}

		// The output total accumulates across the turn's unique messages.
		// An id-less line (older harness versions) cannot be deduped, which
		// makes the total UNMEASURABLE — not approximable. A monitor is
		// accurate or it fails loudly; it never counts-once-and-hopes.
		id := tl.Message.ID
		if id == "" {
			sawUnattributable = true
			continue
		}
		if !counted[id] {
			counted[id] = true
			kf.OutputTokens += u.OutputTokens
		}
	}
	if kf != nil {
		// Measured only when the turn is provably COMPLETE (its boundary
		// was inside the window, or the window held the transcript's true
		// start) and every message was attributable. Anything less zeroes
		// the number so no consumer can mistake a partial sum for a total.
		kf.OutputMeasured = (boundaryFound || !truncated) && !sawUnattributable
		if !kf.OutputMeasured {
			kf.OutputTokens = 0
		}
	}
	return kf
}
