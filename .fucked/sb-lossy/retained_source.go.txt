package contextplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainedSourceExcerpt is one exact span of historical source the host
// carries verbatim. ⟦R<ID>⟧ names it in the summarizer's view and narrative.
// Source identifies the canonical source digest and the original text field;
// Part locates the span inside that field: json:<pointer>; steps into JSON
// text, then bytes:<start>-<end>, or json:<pointer> alone for a JSON number.
// A v1 paragraph excerpt has no Part.
type RetainedSourceExcerpt struct {
	ID     int    `json:"id"`
	Source string `json:"source"`
	Part   string `json:"part,omitempty"`
	Text   string `json:"text"`
}

func (e RetainedSourceExcerpt) coordinate() string {
	if e.Part == "" {
		return e.Source
	}
	return e.Source + "#" + e.Part
}

// prepareRetainedSource replaces each exact span of the removed source with
// its placeholder and returns the view, the carried and new excerpts, and the
// carried drop record. priorSealed must come from host checkpoint metadata;
// model text cannot mark itself as a trusted envelope.
func prepareRetainedSource(canonical string, priorSealed bool) (string, []RetainedSourceExcerpt, *RetainedDrop, error) {
	if canonical == "" {
		return "", nil, nil, nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canonical), &root); err != nil || root == nil {
		return "", nil, nil, errors.New("canonical summary source is not an object")
	}
	var prior string
	if raw := root["prior_summary"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &prior); err != nil {
			return "", nil, nil, errors.New("canonical prior summary is not text")
		}
	}
	digest := sha256.Sum256([]byte(canonical))
	sourceID := "sha256:" + hex.EncodeToString(digest[:])
	r := &spanRetainer{}
	var dropped *RetainedDrop
	if priorSealed {
		sealed, err := decodeRetainedEnvelope(prior)
		if err != nil {
			return "", nil, nil, err
		}
		prior, dropped = sealed.Narrative, sealed.Dropped
		r.out, r.next = append(r.out, sealed.Retained...), sealed.lastID()
	} else {
		prior = r.text(prior, sourceID+"#prior_summary", "")
	}
	priorJSON, _ := json.Marshal(prior)
	root["prior_summary"] = priorJSON
	rows, err := decodeRawArray(root["removed_source_data"])
	if err != nil {
		return "", nil, nil, fmt.Errorf("removed_source_data: %w", err)
	}
	for i := range rows {
		rows[i], err = retainSourceRow(rows[i], i, sourceID, r)
		if err != nil {
			return "", nil, nil, fmt.Errorf("removed_source_data[%d]: %w", i, err)
		}
	}
	rowsJSON, _ := json.Marshal(rows)
	root["removed_source_data"] = rowsJSON
	prepared, err := json.Marshal(root)
	if err != nil {
		return "", nil, nil, errors.New("could not encode prepared summary source")
	}
	if r.out == nil {
		r.out = []RetainedSourceExcerpt{}
	}
	return string(prepared), r.out, dropped, nil
}

func retainSourceRow(raw json.RawMessage, index int, sourceID string, r *spanRetainer) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return retainTurnArray(trimmed, index, sourceID, "", r)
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
			coordinate := fmt.Sprintf("%s#removed_source_data[%d].%s[%d].text%s", sourceID, index, key, i, entryMeta)
			blocks[i], err = retainTextBlock(blocks[i], coordinate, r)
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
			coordinate := fmt.Sprintf("%s#removed_source_data[%d].turn_data[%d].quoted_data[%d].text%s", sourceID, index, i, j, turnMeta)
			blocks[j], err = retainTextBlock(blocks[j], coordinate, r)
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

func retainTurnArray(raw json.RawMessage, sourceIndex int, sourceID, parentMeta string, r *spanRetainer) (json.RawMessage, error) {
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
			coordinate := fmt.Sprintf("%s#removed_source_data[%d][%d].quoted_data[%d].text%s", sourceID, sourceIndex, i, j, meta)
			blocks[j], err = retainTextBlock(blocks[j], coordinate, r)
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

// retainTextBlock leaves reasoning for the summarizer to compress. Any other
// block's text is retained by its declared shape: a quoted tool or media block
// is JSON and is walked by field; plain text is lexed.
func retainTextBlock(raw json.RawMessage, coordinate string, r *spanRetainer) (json.RawMessage, error) {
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
	source := coordinate + metadataCoordinate(block, "type")
	view, structured := r.json(text, source, "")
	switch {
	case structured:
	case blockType == "quoted_structured_data" && text != "":
		view = r.keep(source, "", text) // declared structure that is not JSON: one unit
	default:
		view = r.text(text, source, "")
	}
	block["text"], _ = json.Marshal(view)
	return json.Marshal(block)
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
