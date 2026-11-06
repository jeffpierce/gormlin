package contextplan

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	retainedEnvelopeFormatV1 = "gormlin-retained-source-v1"
	retainedEnvelopeFormat   = "gormlin-retained-source-v2"
)

var errInvalidEnvelope = errors.New("host-marked retained summary envelope is invalid")

// retainedEnvelope is a decoded host seal: the generated narrative, the exact
// excerpts it kept (oldest first), and the record of those the bound dropped.
type retainedEnvelope struct {
	Narrative string
	Retained  []RetainedSourceExcerpt
	Dropped   *RetainedDrop
}

// lastID is the highest excerpt id the envelope's chain has issued.
func (e retainedEnvelope) lastID() int {
	id := 0
	if n := len(e.Retained); n > 0 {
		id = e.Retained[n-1].ID
	}
	if e.Dropped != nil && e.Dropped.LastID > id {
		id = e.Dropped.LastID
	}
	return id
}

// The v2 wire groups the spans of one source text field under its coordinate.
// Ref is the span's placeholder itself, so a reader matches ⟦R12⟧ in the
// narrative to its text without inferring a numbering.
type retainedSpanWire struct {
	Ref  string `json:"ref"`
	Part string `json:"part,omitempty"`
	retainedTextWire
}

// placeholderID reads the id of a ⟦R<id>⟧ ref, or 0 when it is not one.
func placeholderID(ref string) int {
	digits, ok := strings.CutPrefix(ref, placeholderOpen+"R")
	if digits, ok = strings.CutSuffix(digits, placeholderClose); !ok || digits == "" || digits[0] == '0' {
		return 0
	}
	id := 0
	for i := 0; i < len(digits); i++ {
		if !isDigit(digits[i]) || id > 1<<30 {
			return 0
		}
		id = id*10 + int(digits[i]-'0')
	}
	return id
}

type retainedGroupWire struct {
	Source string             `json:"source"`
	Spans  []retainedSpanWire `json:"spans"`
}

type retainedEnvelopeWire struct {
	Format    string              `json:"format"`
	Narrative string              `json:"narrative"`
	Retained  []retainedGroupWire `json:"retained_source_data"`
	Dropped   *RetainedDrop       `json:"dropped_source_data,omitempty"`
}

// The v1 wire listed whole paragraphs, each with its own coordinate.
type retainedExcerptV1Wire struct {
	Source string `json:"source"`
	retainedTextWire
}

func groupRetained(items []RetainedSourceExcerpt, spans []retainedSpanWire) []retainedGroupWire {
	groups := []retainedGroupWire{}
	for i, item := range items {
		if n := len(groups); n > 0 && groups[n-1].Source == item.Source {
			groups[n-1].Spans = append(groups[n-1].Spans, spans[i])
			continue
		}
		groups = append(groups, retainedGroupWire{Source: item.Source, Spans: []retainedSpanWire{spans[i]}})
	}
	return groups
}

// decodeRetainedEnvelope reads a seal the caller already knows came from host
// checkpoint metadata. v1 paragraphs are numbered 1..n in their order.
func decodeRetainedEnvelope(text string) (retainedEnvelope, error) {
	var head struct {
		Format string `json:"format"`
	}
	if len(text) > retainedEnvelopeLimit || json.Unmarshal([]byte(text), &head) != nil {
		return retainedEnvelope{}, errInvalidEnvelope
	}
	switch head.Format {
	case retainedEnvelopeFormatV1:
		var raw struct {
			Format    string                  `json:"format"`
			Narrative string                  `json:"narrative"`
			Retained  []retainedExcerptV1Wire `json:"retained_source_data"`
		}
		if err := strictDecode(text, &raw); err != nil || raw.Retained == nil {
			return retainedEnvelope{}, errInvalidEnvelope
		}
		out := retainedEnvelope{Narrative: raw.Narrative, Retained: make([]RetainedSourceExcerpt, 0, len(raw.Retained))}
		for i, item := range raw.Retained {
			restored, err := restoreRetainedText(item.retainedTextWire, true)
			if err != nil || item.Source == "" {
				return retainedEnvelope{}, errors.New("host-marked retained summary has an invalid source excerpt")
			}
			out.Retained = append(out.Retained, RetainedSourceExcerpt{ID: i + 1, Source: item.Source, Text: restored})
		}
		return out, nil
	case retainedEnvelopeFormat:
		var raw retainedEnvelopeWire
		if err := strictDecode(text, &raw); err != nil || raw.Retained == nil {
			return retainedEnvelope{}, errInvalidEnvelope
		}
		return decodeRetainedGroups(raw)
	}
	return retainedEnvelope{}, errInvalidEnvelope
}

func decodeRetainedGroups(raw retainedEnvelopeWire) (retainedEnvelope, error) {
	out := retainedEnvelope{Narrative: raw.Narrative, Retained: []RetainedSourceExcerpt{}, Dropped: raw.Dropped}
	last := 0
	if d := raw.Dropped; d != nil {
		if d.Count <= 0 || d.FirstID <= 0 || d.LastID < d.FirstID || d.FirstSource == "" || d.LastSource == "" {
			return retainedEnvelope{}, errors.New("host-marked retained summary has an invalid drop record")
		}
		last = d.LastID
	}
	invalid := errors.New("host-marked retained summary has an invalid source excerpt")
	for _, group := range raw.Retained {
		if group.Source == "" || len(group.Spans) == 0 {
			return retainedEnvelope{}, invalid
		}
		for _, span := range group.Spans {
			restored, err := restoreRetainedText(span.retainedTextWire, false)
			if err != nil || restored == "" || placeholderID(span.Ref) <= last {
				return retainedEnvelope{}, invalid
			}
			out.Retained = append(out.Retained, RetainedSourceExcerpt{ID: placeholderID(span.Ref), Source: group.Source, Part: span.Part, Text: restored})
			last = placeholderID(span.Ref)
		}
	}
	return out, nil
}

func strictDecode(text string, into any) error {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("host-marked retained summary envelope has trailing data")
	}
	return nil
}
