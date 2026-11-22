package dom

import (
	"encoding/json"
	"errors"
	"strings"
)

func decodeNativePage(raw string) (PageRead, error) {
	var envelope struct {
		URL                string            `json:"url"`
		Title              string            `json:"title"`
		DocumentReadyState string            `json:"document_ready_state"`
		Text               string            `json:"text"`
		TextOffset         int               `json:"text_offset"`
		NextOffset         *int              `json:"next_offset"`
		TotalChars         *int              `json:"total_chars"`
		Viewport           *ViewportGeometry `json:"viewport"`
		Elements           []SnapshotElement `json:"elements"`
		Truncated          bool              `json:"truncated"`
		TruncationReasons  []string          `json:"truncation_reasons"`
		Limits             ReadLimits        `json:"limits"`
		FormValues         FieldValues       `json:"form_values"`
		Error              string            `json:"error"`
	}
	if strings.TrimSpace(raw) == "" {
		return PageRead{}, &NativeReadError{Code: "result_type", cause: errors.New("empty result")}
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return PageRead{}, &NativeReadError{Code: "result_type", cause: err}
	}
	if envelope.Error != "" {
		return PageRead{}, &NativeReadError{Code: "evaluation_failed", cause: errors.New("page evaluation returned an error")}
	}
	if envelope.Viewport != nil && !envelope.Viewport.valid() {
		return PageRead{}, &NativeReadError{Code: "result_type", cause: errors.New("non-finite page viewport measurement")}
	}
	// A readyState outside loading/interactive/complete is carried verbatim
	// (bounded); an empty one means the page reported nothing.
	ready := envelope.DocumentReadyState
	if len(ready) > 64 {
		ready = ready[:64]
	}
	if ready == "" {
		ready = "unavailable"
	}
	return PageRead{URL: envelope.URL, Title: envelope.Title, DocumentReadyState: ready,
		Text: envelope.Text, TextOffset: envelope.TextOffset, NextOffset: envelope.NextOffset, TotalChars: envelope.TotalChars, Viewport: envelope.Viewport, Elements: envelope.Elements, Truncated: envelope.Truncated,
		TruncationReasons: envelope.TruncationReasons, Limits: envelope.Limits, FormValues: envelope.FormValues}, nil
}
