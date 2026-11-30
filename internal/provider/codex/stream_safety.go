package codex

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// observeSafetyBuffering handles Codex's model/safetyBuffering/updated
// notification: the provider reporting that a response entered transient
// safety buffering (Codex app-server docs). Its payload, per the schema the
// installed codex-cli 0.171.0-alpha.13.2 generates and openai/codex
// model.rs/common.rs, is {threadId, turnId, model, useCases[], reasons[],
// showBufferingUi, fasterModel|null} - there is no "message" field.
//
// Nothing in it is something the operator can act on, and a turn the provider
// actually stops still fails through observeError/failure with a WARN and the
// policy_blocked sentence. It used to log a WARN "codex: provider turn warning"
// per notification, reading the nonexistent "message" (always empty): one Sol
// review turn produced 55 in about a second (op d12f697f, Mon 2026-11-30 14:12
// PT) and they filled Diagnostics (Jeff 14:15 PT: 'ton of codex provider turn
// warnings in my diagnostics'). An earlier version of this comment said the
// payload was undocumented; that was wrong (Sonnet review, run 66b38daf).
//
// Now: INFO with the documented values on the first notification of a turn and
// whenever reasons or showBufferingUi change, DEBUG with a count otherwise. The
// turn evidence records it once.
func (e turnEmitter) observeSafetyBuffering(params json.RawMessage) {
	e.signals.safetyBuffering++
	var wire struct {
		Model           string            `json:"model"`
		UseCases        []json.RawMessage `json:"useCases"`
		Reasons         []json.RawMessage `json:"reasons"`
		ShowBufferingUI *bool             `json:"showBufferingUi"`
		FasterModel     *string           `json:"fasterModel"`
	}
	decoded := json.Unmarshal(params, &wire) == nil
	reasons := boundedList(wire.Reasons)
	show := "unreported"
	if wire.ShowBufferingUI != nil {
		show = strconv.FormatBool(*wire.ShowBufferingUI)
	}
	state := reasons + "|" + show
	if e.signals.safetyBuffering > 1 && state == e.signals.safetyBufferingState {
		e.log.Debug("codex: provider safety buffering updated", e.coordinates("count", e.signals.safetyBuffering)...)
		return
	}
	e.signals.safetyBufferingState = state
	faster := ""
	if wire.FasterModel != nil {
		faster = providerSentence(*wire.FasterModel)
	}
	attrs := e.coordinates("receipt", true, "count", e.signals.safetyBuffering, "params_bytes", len(params),
		"decoded", decoded, "model", providerSentence(wire.Model), "use_cases", boundedList(wire.UseCases),
		"reasons", reasons, "show_buffering_ui", show, "faster_model", faster)
	if !decoded {
		attrs = append(attrs, "params_shape", payloadShape(params))
	}
	e.log.Info("codex: provider safety buffering updated", attrs...)
	if e.signals.safetyBuffering == 1 {
		e.record("safety_buffering_updated")
	}
}

const (
	safetyListLimit  = 8
	safetyShapeLimit = 512
)

// boundedList renders at most safetyListLimit entries: strings through
// providerSentence, anything else as its JSON shape.
func boundedList(items []json.RawMessage) string {
	parts := make([]string, 0, safetyListLimit+1)
	for i, item := range items {
		if i == safetyListLimit {
			parts = append(parts, fmt.Sprintf("+%d more", len(items)-safetyListLimit))
			break
		}
		var s string
		if json.Unmarshal(item, &s) == nil {
			parts = append(parts, providerSentence(s))
			continue
		}
		parts = append(parts, valueShape(item))
	}
	return strings.Join(parts, ",")
}

// payloadShape describes a JSON value without its string content, for a
// payload that did not decode as documented: key=true|false|<number>|
// string(<len>)|object|array|null, sorted by key, cut at safetyShapeLimit.
func payloadShape(raw json.RawMessage) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "not_an_object"
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		part := providerSentence(key) + "=" + valueShape(fields[key])
		if b.Len()+len(part)+1 > safetyShapeLimit {
			b.WriteString(" ...")
			break
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(part)
	}
	return b.String()
}

func valueShape(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "empty"
	}
	switch text[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "string(invalid)"
		}
		return "string(" + strconv.Itoa(len(s)) + ")"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f', 'n':
		return text
	default:
		if _, err := strconv.ParseFloat(text, 64); err == nil && len(text) <= 32 {
			return text
		}
		return "number"
	}
}
