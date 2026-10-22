package contextplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const retainedEnvelopeFormat = "gormlin-retained-source-v1"
const retainedEnvelopeLimit = 256 << 10

// RetainedSourceExcerpt is an exact, host-carried historical source paragraph.
// Source identifies the canonical source digest and the original text field.
type RetainedSourceExcerpt struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

type textSpan struct{ start, end int }

var (
	retainedDigit  = regexp.MustCompile(`[0-9]`)
	retainedRecord = regexp.MustCompile(`^\s*[^:=\s][^:=]*[:=]\s*\S`)
	retainedPath   = regexp.MustCompile(`(?:^|\s)(?:[A-Za-z]:[\\/]|/)[^\s]+`)
)

// prepareRetainedSource separates exact-looking historical data from prose.
// priorSealed must come from host checkpoint metadata; model text cannot mark
// itself as a trusted envelope.
func prepareRetainedSource(canonical string, priorSealed bool) (string, []RetainedSourceExcerpt, error) {
	if canonical == "" {
		return "", nil, nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canonical), &root); err != nil || root == nil {
		return "", nil, errors.New("canonical summary source is not an object")
	}
	var prior string
	if raw := root["prior_summary"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &prior); err != nil {
			return "", nil, errors.New("canonical prior summary is not text")
		}
	}
	digest := sha256.Sum256([]byte(canonical))
	sourceID := hex.EncodeToString(digest[:])
	var retained []RetainedSourceExcerpt
	if priorSealed {
		sealed, err := decodeRetainedEnvelope(prior)
		if err != nil {
			return "", nil, err
		}
		prior = sealed.Narrative
		retained = append(retained, sealed.Retained...)
	} else {
		prior = retainText(prior, "prior_summary", sourceID, &retained)
	}
	priorJSON, _ := json.Marshal(prior)
	root["prior_summary"] = priorJSON
	rows, err := decodeRawArray(root["removed_source_data"])
	if err != nil {
		return "", nil, fmt.Errorf("removed_source_data: %w", err)
	}
	for i := range rows {
		rows[i], err = retainSourceRow(rows[i], i, sourceID, &retained)
		if err != nil {
			return "", nil, fmt.Errorf("removed_source_data[%d]: %w", i, err)
		}
	}
	rowsJSON, _ := json.Marshal(rows)
	root["removed_source_data"] = rowsJSON
	prepared, err := json.Marshal(root)
	if err != nil {
		return "", nil, errors.New("could not encode prepared summary source")
	}
	if retained == nil {
		retained = []RetainedSourceExcerpt{}
	}
	return string(prepared), retained, nil
}

func retainSourceRow(raw json.RawMessage, index int, digest string, retained *[]RetainedSourceExcerpt) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return retainTurnArray(trimmed, index, digest, "", retained)
	}
	var row map[string]json.RawMessage
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	entryMeta := metadataCoordinate(row, "generation", "operation_id", "kind")
	for _, key := range []string{"user_data", "assistant_data"} {
		blocks, err := decodeRawArray(row[key])
		if err != nil {
			return nil, err
		}
		for i := range blocks {
			coordinate := fmt.Sprintf("removed_source_data[%d].%s[%d].text%s", index, key, i, entryMeta)
			blocks[i], err = retainTextBlock(blocks[i], coordinate, digest, retained)
			if err != nil {
				return nil, err
			}
		}
		if len(row[key]) != 0 {
			encoded, _ := json.Marshal(blocks)
			row[key] = encoded
		}
	}
	turns, err := decodeRawArray(row["turn_data"])
	if err != nil {
		return nil, err
	}
	for i := range turns {
		var turn map[string]json.RawMessage
		if err = json.Unmarshal(turns[i], &turn); err != nil {
			return nil, err
		}
		blocks, decodeErr := decodeRawArray(turn["quoted_data"])
		if decodeErr != nil {
			return nil, decodeErr
		}
		turnMeta := entryMeta + metadataCoordinate(turn, "role", "sequence")
		for j := range blocks {
			coordinate := fmt.Sprintf("removed_source_data[%d].turn_data[%d].quoted_data[%d].text%s", index, i, j, turnMeta)
			blocks[j], err = retainTextBlock(blocks[j], coordinate, digest, retained)
			if err != nil {
				return nil, err
			}
		}
		if len(turn["quoted_data"]) != 0 {
			turn["quoted_data"], _ = json.Marshal(blocks)
		}
		turns[i], _ = json.Marshal(turn)
	}
	if len(row["turn_data"]) != 0 {
		row["turn_data"], _ = json.Marshal(turns)
	}
	return json.Marshal(row)
}

func retainTurnArray(raw json.RawMessage, sourceIndex int, digest, parentMeta string, retained *[]RetainedSourceExcerpt) (json.RawMessage, error) {
	turns, err := decodeRawArray(raw)
	if err != nil {
		return nil, err
	}
	for i := range turns {
		var turn map[string]json.RawMessage
		if err = json.Unmarshal(turns[i], &turn); err != nil {
			return nil, err
		}
		blocks, decodeErr := decodeRawArray(turn["quoted_data"])
		if decodeErr != nil {
			return nil, decodeErr
		}
		meta := parentMeta + metadataCoordinate(turn, "role", "sequence")
		for j := range blocks {
			coordinate := fmt.Sprintf("removed_source_data[%d][%d].quoted_data[%d].text%s", sourceIndex, i, j, meta)
			blocks[j], err = retainTextBlock(blocks[j], coordinate, digest, retained)
			if err != nil {
				return nil, err
			}
		}
		if len(turn["quoted_data"]) != 0 {
			turn["quoted_data"], _ = json.Marshal(blocks)
		}
		turns[i], _ = json.Marshal(turn)
	}
	return json.Marshal(turns)
}

func metadataCoordinate(values map[string]json.RawMessage, keys ...string) string {
	var parts []string
	for _, key := range keys {
		if raw := values[key]; len(raw) != 0 {
			parts = append(parts, key+"="+string(bytes.TrimSpace(raw)))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "{source_metadata:" + strings.Join(parts, ",") + "}"
}

func retainTextBlock(raw json.RawMessage, coordinate, digest string, retained *[]RetainedSourceExcerpt) (json.RawMessage, error) {
	var block map[string]json.RawMessage
	if err := json.Unmarshal(raw, &block); err != nil {
		return nil, err
	}
	var blockType string
	_ = json.Unmarshal(block["type"], &blockType)
	if seam.ContentBlockType(blockType) == seam.ContentBlockReasoning {
		return raw, nil
	}
	var text string
	if len(block["text"]) == 0 || json.Unmarshal(block["text"], &text) != nil {
		return raw, nil
	}
	coordinate += metadataCoordinate(block, "type")
	block["text"], _ = json.Marshal(retainText(text, coordinate, digest, retained))
	return json.Marshal(block)
}

func retainText(text, coordinate, digest string, retained *[]RetainedSourceExcerpt) string {
	spans := paragraphSpans(text)
	if len(spans) == 0 {
		return text
	}
	var out strings.Builder
	last := 0
	for i, span := range spans {
		out.WriteString(text[last:span.start])
		paragraph := text[span.start:span.end]
		if looksExactData(paragraph) {
			*retained = append(*retained, RetainedSourceExcerpt{
				Source: fmt.Sprintf("sha256:%s#%s#paragraph=%d", digest, coordinate, i+1), Text: paragraph,
			})
			out.WriteString(fmt.Sprintf("[host-retained historical source paragraph %d; see retained_source_data]", i+1))
		} else {
			out.WriteString(paragraph)
		}
		last = span.end
	}
	out.WriteString(text[last:])
	return out.String()
}

func paragraphSpans(text string) []textSpan {
	var spans []textSpan
	start, lineStart, fence := 0, 0, byte(0)
	for lineStart < len(text) {
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += lineStart
		}
		contentEnd := lineEnd
		if contentEnd > lineStart && text[contentEnd-1] == '\r' {
			contentEnd--
		}
		line := text[lineStart:contentEnd]
		trimmed := strings.TrimSpace(line)
		if fence == 0 && len(trimmed) >= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			fence = trimmed[0]
		} else if fence != 0 && strings.HasPrefix(trimmed, strings.Repeat(string(fence), 3)) {
			fence = 0
		}
		if fence == 0 && strings.TrimSpace(line) == "" {
			if start < lineStart {
				spans = append(spans, textSpan{start, lineStart})
			}
			start = lineEnd
			if lineEnd < len(text) {
				start++
			}
		}
		if lineEnd == len(text) {
			lineStart = len(text)
		} else {
			lineStart = lineEnd + 1
		}
	}
	if start < len(text) {
		spans = append(spans, textSpan{start, len(text)})
	}
	return spans
}

func looksExactData(paragraph string) bool {
	if retainedDigit.MatchString(paragraph) || strings.Contains(paragraph, "`") || strings.Contains(paragraph, "~~~") || strings.Contains(paragraph, "|") ||
		strings.Contains(paragraph, "://") || retainedPath.MatchString(paragraph) {
		return true
	}
	for _, line := range strings.Split(paragraph, "\n") {
		if retainedRecord.MatchString(strings.TrimSuffix(line, "\r")) {
			return true
		}
	}
	return false
}

func decodeRawArray(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
