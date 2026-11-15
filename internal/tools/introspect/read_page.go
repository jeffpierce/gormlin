package introspect

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// A continuation is scoped to the caller and exact selected history. Refuse
// changed history rather than silently mixing pages from different turns.
type thinkingCursor struct {
	Digest string `json:"digest"`
	Turn   int    `json:"turn"`
	Block  int    `json:"block"`
	Rune   int    `json:"rune"`
}

func runRead(input []Turn, source string, requested []int, paging ...string) (map[string]interface{}, error) {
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
	token, scope := "", ""
	if len(paging) > 0 {
		token = paging[0]
	}
	if len(paging) > 1 {
		scope = paging[1]
	}
	digest, err := thinkingDigest(input, selected, scope)
	if err != nil {
		return nil, err
	}
	cursor := thinkingCursor{Digest: digest}
	if token != "" {
		data, decodeErr := base64.RawURLEncoding.DecodeString(token)
		if decodeErr != nil || json.Unmarshal(data, &cursor) != nil {
			return nil, fmt.Errorf("invalid thinking cursor")
		}
		if cursor.Digest != digest {
			return nil, fmt.Errorf("thinking cursor no longer matches this caller, selection, or history; restart the read with the same turns and no cursor")
		}
		if cursor.Turn < 0 || cursor.Turn >= len(selected) || cursor.Block < 0 || cursor.Rune < 0 {
			return nil, fmt.Errorf("invalid thinking cursor position")
		}
	}
	turns := buildTurns(input)
	entries := make([]readEntry, 0, len(selected))
	missing := make([]int, 0)
	budget := maxReadRunes
	next := ""
	for pos := cursor.Turn; pos < len(selected); pos++ {
		n := selected[pos]
		if n > len(turns) {
			if pos == cursor.Turn && (cursor.Block != 0 || cursor.Rune != 0) {
				return nil, fmt.Errorf("invalid thinking cursor position")
			}
			missing = append(missing, n)
			continue
		}
		t := turns[n-1]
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

func thinkingDigest(input []Turn, selected []int, scope string) (string, error) {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	if err := encoder.Encode(struct {
		Scope string
		Turns []int
	}{scope, selected}); err != nil {
		return "", err
	}
	for _, n := range selected {
		if n <= len(input) {
			if err := encoder.Encode(input[n-1]); err != nil {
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
