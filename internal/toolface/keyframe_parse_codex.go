// ported from gormlin-app internal/mcp/server/keyframe.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from keyframe_parse_claude.go/keyframe_format.go
// for the 300-line bound; this part carries the Codex dialect parser.
// divergences: none.
package toolface

import (
	"bytes"
	"encoding/json"
	"time"
)

type codexTranscriptLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   struct {
		Type        string `json:"type"`
		Model       string `json:"model"`
		Effort      string `json:"effort"`
		Originator  string `json:"originator"`
		CLIVersion  string `json:"cli_version"`
		CompletedAt int64  `json:"completed_at"`
		Info        struct {
			// LastTokenUsage is the most recent API CALL's own numbers.
			// input_tokens is that call's whole prompt (Responses API
			// semantics, cached included) — a genuine position, measured
			// growing 24k→151k monotonically through a 39-call turn.
			// output_tokens is that call alone — NOT the turn's output.
			LastTokenUsage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"last_token_usage"`
			// TotalTokenUsage is cumulative across the SESSION, and it is
			// the duplicate-proof source for turn output: token_count
			// events can be emitted twice for one call (measured: identical
			// consecutive events, totals unchanged), so summing last_* per
			// event double-counts, while a delta of totals cannot.
			//
			// A POINTER, LIKE THE BILLING METER'S. A capture without
			// totals (older codex) must read as ABSENT, not as zero — the
			// turn output is then unmeasurable, and it reports exactly
			// that. No fallback to the last call's number: a monitor is
			// accurate or it fails loudly.
			TotalTokenUsage *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"total_token_usage"`
		} `json:"info"`
	} `json:"payload"`
}

func parseCodexKeyframe(lines [][]byte, truncated bool) *TranscriptKeyframe {
	kf := &TranscriptKeyframe{}
	var haveContext, haveUsage, haveCompletion, haveSession bool
	// Turn-output bookkeeping (see the token_count case): the newest total,
	// whether totals exist at all in this capture, whether the walk has
	// crossed the newest real user prompt, and whether the previous turn's
	// closing total has refined the provisional output.
	var newestTotalOut int
	var totalsSeen, crossedBoundary, usageFinal bool

	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var tl codexTranscriptLine
		if err := json.Unmarshal(line, &tl); err != nil {
			continue
		}

		switch {
		case tl.Type == "turn_context" && !haveContext:
			kf.Model = tl.Payload.Model
			kf.Effort = tl.Payload.Effort
			haveContext = kf.Model != "" || kf.Effort != ""
		case tl.Type == "event_msg" && tl.Payload.Type == "token_count":
			if !haveUsage {
				// Newest token_count: the last call's whole prompt IS the
				// position (one call's number, never a sum — the claude
				// path's rule, and here the semantics were measured to
				// hold). Output provisionally assumes this is the
				// session's first turn; the boundary case below refines it.
				u := tl.Payload.Info.LastTokenUsage
				kf.ContextTokens = u.InputTokens
				if t := tl.Payload.Info.TotalTokenUsage; t != nil {
					kf.OutputTokens = t.OutputTokens
					newestTotalOut = t.OutputTokens
					totalsSeen = true
				}
				haveUsage = u.InputTokens != 0 || u.OutputTokens != 0 || totalsSeen
			} else if crossedBoundary && !usageFinal && totalsSeen {
				// First token_count on the far side of the newest user
				// prompt = the previous turn's closing total. The turn's
				// output is the cumulative delta — immune to codex's
				// duplicate token_count events, where a per-event sum of
				// last_token_usage would double-count.
				if t := tl.Payload.Info.TotalTokenUsage; t != nil {
					kf.OutputTokens = newestTotalOut - t.OutputTokens
					usageFinal = true
				}
			}
		case tl.Type == "event_msg" && tl.Payload.Type == "user_message" && haveUsage:
			// The operator speaking, seen only after the newest token_count
			// — a trailing unanswered prompt belongs to the next turn, same
			// rule as the claude path.
			crossedBoundary = true
		case tl.Type == "event_msg" && tl.Payload.Type == "task_complete" && !haveCompletion:
			if tl.Payload.CompletedAt != 0 {
				kf.LastAssistant = time.Unix(tl.Payload.CompletedAt, 0)
			} else if ts, err := time.Parse(time.RFC3339Nano, tl.Timestamp); err == nil {
				kf.LastAssistant = ts
			}
			haveCompletion = !kf.LastAssistant.IsZero()
		case tl.Type == "session_meta" && !haveSession:
			kf.Harness = tl.Payload.Originator
			kf.HarnessVersion = tl.Payload.CLIVersion
			haveSession = kf.Harness != "" || kf.HarnessVersion != ""
		}

		// usageFinal, not haveUsage: breaking on the newest token_count
		// alone would exit before the walk reaches the previous turn's
		// closing total, freezing the provisional first-turn output for
		// every turn. A genuine first turn has no boundary to find and
		// scans the tail out — bounded by keyframeTailBytes, the same cost
		// as before.
		if haveContext && usageFinal && haveCompletion && haveSession {
			break
		}
	}
	if !haveContext && !haveUsage && !haveCompletion && !haveSession {
		return nil
	}
	// Measured only via the boundary delta, or when the capture carries
	// totals AND the window held the session's true start (a genuine first
	// turn, where the total IS the turn). No totals, or a boundary lost to
	// truncation, is unmeasured — and zeroed, so nothing downstream can
	// read a provisional number as a fact.
	kf.OutputMeasured = usageFinal || (totalsSeen && !truncated)
	if !kf.OutputMeasured {
		kf.OutputTokens = 0
	}
	return kf
}
