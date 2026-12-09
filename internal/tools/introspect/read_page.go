package introspect

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// A continuation records the page position and a fingerprint of the caller's
// selected history. Caller identity comes from the admitted execution context.
type thinkingCursor struct {
	Digest string `json:"digest"`
	Turn   int    `json:"turn"`
	Block  int    `json:"block"`
	Rune   int    `json:"rune"`
}

func runRead(ctx context.Context, input []Turn, source string, requested []int, token string) (map[string]interface{}, error) {
	selected, err := selectedThinkingTurns(requested)
	if err != nil {
		return nil, err
	}
	turns := make(map[int]Turn, len(input))
	for i, t := range input {
		turns[i+1] = t
	}
	return readThinkingWindowPage(ctx, turns, source, selected, token)
}

func selectedThinkingTurns(requested []int) ([]int, error) {
	if len(requested) == 0 {
		return nil, fmt.Errorf("turns is required for read mode; pass turn numbers from index")
	}
	seen := map[int]bool{}
	selected := make([]int, 0, len(requested))
	for _, n := range requested {
		if n < 1 {
			return nil, fmt.Errorf("turns entries must be positive integers")
		}
		if !seen[n] {
			seen[n] = true
			selected = append(selected, n)
		}
	}
	if len(selected) > maxTurnsPerRead {
		return nil, fmt.Errorf("read mode accepts at most %d turns per call; requested %d", maxTurnsPerRead, len(selected))
	}
	return selected, nil
}

func parseThinkingCursor(token string) (thinkingCursor, error) {
	var cursor thinkingCursor
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(data, &cursor) != nil || encodeThinkingCursor(cursor) != token {
		return cursor, fmt.Errorf("invalid thinking cursor")
	}
	if fingerprint, err := hex.DecodeString(cursor.Digest); err != nil || len(fingerprint) != sha256.Size {
		return cursor, fmt.Errorf("invalid thinking cursor")
	}
	if cursor.Turn < 0 || cursor.Turn >= maxTurnsPerRead || cursor.Block < 0 || cursor.Rune < 0 {
		return cursor, fmt.Errorf("invalid thinking cursor position")
	}
	return cursor, nil
}

func readThinkingWindowPage(ctx context.Context, input map[int]Turn, source string, selected []int, token string) (map[string]interface{}, error) {
	digest, err := thinkingDigest(input, selected, string(tools.ExecutionContextFrom(ctx).ConversationTarget.ConversationID))
	if err != nil {
		return nil, err
	}
	return renderThinkingReadPage(ctx, input, source, selected, token, digest)
}

func renderThinkingReadPage(ctx context.Context, input map[int]Turn, source string, selected []int, token, digest string) (map[string]interface{}, error) {
	exec := tools.ExecutionContextFrom(ctx)
	cursor := thinkingCursor{Digest: digest}
	if token != "" {
		var err error
		cursor, err = parseThinkingCursor(token)
		if err != nil {
			return nil, err
		}
		if cursor.Digest != digest {
			slog.InfoContext(ctx, "introspect.thinking cursor reset", "receipt", true, "module", "introspect",
				"operation_id", exec.OperationID, "tool_call_id", exec.ToolCallID,
				"conversation_id", exec.ConversationTarget.ConversationID, "cause", "cursor_fingerprint_mismatch")
			cursor = thinkingCursor{Digest: digest}
		} else if cursor.Turn >= len(selected) {
			return nil, fmt.Errorf("invalid thinking cursor position")
		}
	}
	entries := make([]readEntry, 0, len(selected))
	missing := make([]int, 0)
	budget := maxReadRunes
	next := ""
	for pos := cursor.Turn; pos < len(selected); pos++ {
		n := selected[pos]
		item, found := input[n]
		if !found {
			if pos == cursor.Turn && (cursor.Block != 0 || cursor.Rune != 0) {
				return nil, fmt.Errorf("invalid thinking cursor position")
			}
			missing = append(missing, n)
			continue
		}
		t := buildTurns([]Turn{item})[0]
		entry := readEntry{Turn: n, Anchor: t.anchor, Interrupted: t.interrupted, Blocks: []readBlock{}}
		start, offset := 0, 0
		if pos == cursor.Turn {
			start, offset = cursor.Block, cursor.Rune
		}
		if start > len(t.blocks) || (start == len(t.blocks) && offset != 0) {
			return nil, fmt.Errorf("invalid thinking cursor block")
		}
		if !hasThinking(t) {
			entry.Note = "no reasoning blocks recorded for this turn"
		}
		for index := start; index < len(t.blocks); index++ {
			b := t.blocks[index]
			text, kind := b.text, "thinking"
			if b.redacted {
				kind, text = "redacted", b.placeholder
				if text == "" {
					text = redactedPlaceholder(b.signatureLength)
				}
			}
			runes := []rune(text)
			if offset > len(runes) {
				return nil, fmt.Errorf("invalid thinking cursor rune offset")
			}
			// Account for per-block metadata as well as text, including empty blocks
			// and provider placeholders, so no page has an unbounded block array.
			remaining := budget - 64
			if remaining <= 0 {
				next = encodeThinkingCursor(thinkingCursor{digest, pos, index, offset})
				break
			}
			end := len(runes)
			if end-offset > remaining {
				end = offset + remaining
			}
			hit := end < len(runes)
			entry.Blocks = append(entry.Blocks, readBlock{Index: index, Type: kind, Text: string(runes[offset:end]), Offset: offset, Truncated: hit})
			budget -= end - offset + 64
			if hit {
				next = encodeThinkingCursor(thinkingCursor{digest, pos, index, end})
				break
			}
			offset = 0
		}
		entries = append(entries, entry)
		if next != "" {
			break
		}
	}
	result := map[string]interface{}{"mode": "read", "source": source, "requested_turns": selected, "turns": entries, "truncated": next != "", "text": renderReadText(source, entries, missing, next != "")}
	if len(missing) > 0 {
		result["not_found"] = missing
	}
	if next != "" {
		result["next_cursor"] = next
	}
	return capThinkingPage(result, entries, missing, source, selected, digest)
}

func thinkingDigest(input map[int]Turn, selected []int, scope string) (string, error) {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	if err := encoder.Encode(struct {
		Scope string
		Turns []int
	}{scope, selected}); err != nil {
		return "", err
	}
	for _, n := range selected {
		if item, found := input[n]; found {
			if err := encoder.Encode(item); err != nil {
				return "", fmt.Errorf("fingerprint selected thinking history: %w", err)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func encodeThinkingCursor(cursor thinkingCursor) string {
	data, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(data)
}
