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
		Viewport           *ViewportGeometry `json:"viewport"`
		Elements           []SnapshotElement `json:"elements"`
		Truncated          bool              `json:"truncated"`
		TruncationReasons  []string          `json:"truncation_reasons"`
		Limits             ReadLimits        `json:"limits"`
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
	ready := envelope.DocumentReadyState
	if ready != "loading" && ready != "interactive" && ready != "complete" {
		ready = "unknown"
	}
	return PageRead{URL: envelope.URL, Title: envelope.Title, DocumentReadyState: ready,
		Text: envelope.Text, Viewport: envelope.Viewport, Elements: envelope.Elements, Truncated: envelope.Truncated,
		TruncationReasons: envelope.TruncationReasons, Limits: envelope.Limits}, nil
}
