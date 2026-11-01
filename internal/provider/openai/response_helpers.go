package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func event(req seam.DispatchRequest, seq int64, kind seam.StreamEventType, delta *seam.Content, terminal bool) seam.StreamEvent {
	return seam.StreamEvent{StreamID: req.StreamID, Sequence: seq, EventType: kind, MessageID: req.Command.MessageID, Delta: delta, Terminal: terminal}
}

func ptrContent(value seam.Content) *seam.Content { return &value }

func decodeBounded(body io.Reader, target any) error {
	return decodeBoundedSize(body, target, 8<<20)
}

func decodeBoundedSize(body io.Reader, target any, limit int) error {
	raw, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return errors.New("response exceeds bound")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("response has trailing data")
	}
	return nil
}

func boundedRequestID(value string) string {
	if len(value) > 256 || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	return value
}

// Only closed-set API error fields reach logs. Provider messages and echoed
// request content never do; unknown values retain the unknown category.
func rejectionCategory(body io.Reader) (string, string) {
	var wire struct {
		Error struct {
			Code  string `json:"code"`
			Type  string `json:"type"`
			Param string `json:"param"`
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&wire) != nil {
		return "unparsed", "unparsed"
	}
	category := wire.Error.Code
	if category == "" {
		category = wire.Error.Type
	}
	// A code or parameter outside the known set is carried verbatim, bounded.
	return boundedRejectionField(category), boundedRejectionField(wire.Error.Param)
}

// HTTPError retains bounded provider rejection fields. Provider messages are
// redacted from logs by callers; the typed cause carries the safe row detail.
type HTTPError struct {
	Code         int
	ProviderCode string
	Param        string
	Message      string
}

func (e *HTTPError) Error() string {
	value := fmt.Sprintf("openai: HTTP %d", e.Code)
	if e.ProviderCode != "" {
		value += " " + e.ProviderCode
	}
	if e.Param != "" {
		value += " param=" + e.Param
	}
	if e.Message != "" {
		value += ": " + e.Message
	}
	return value
}

func (e *HTTPError) Status() int { return e.Code }

// boundedRejectionField carries a provider-reported value verbatim when it is token-shaped
// (at most 64 bytes of identifier characters); an absent value reads
// "unreported" and a free-text one "non_token_value", so no message body is logged.
func boundedRejectionField(v string) string {
	if v == "" {
		return "unreported"
	}
	if len(v) > 64 {
		return "non_token_value"
	}
	for _, r := range v {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("_-.[]", r) {
			return "non_token_value"
		}
	}
	return v
}

// reportedField is the field as the provider reported it; the "unreported"
// and "unparsed" placeholders of the log vocabulary read as empty.
func reportedField(v string) string {
	if v == "unreported" || v == "unparsed" || v == "non_token_value" {
		return ""
	}
	return v
}
