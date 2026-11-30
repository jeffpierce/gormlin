package codex

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// observeSafetyBuffering handles Codex's model/safetyBuffering/updated
// notification. It reports the state of the provider's own safety buffering
// for this turn; nothing in it is something the operator can act on, and a
// turn the provider actually stops still fails through observeError/failure
// with its own warning. It used to log a WARN "codex: provider turn warning"
// per notification with an empty message: one Sol review turn produced 55 of
// them in about a second (op d12f697f, Mon 2026-11-30 14:12 PT), and they
// filled Diagnostics (Jeff 14:15 PT: 'ton of codex provider turn warnings in
// my diagnostics').
//
// Gormlin has no documented schema for the payload, and the old code read a
// "message" field that was always empty. So the first notification of a turn
// is logged at INFO with the payload's SHAPE - its keys, the value of each
// boolean or number, and the length of each string - never string content.
// Later ones are DEBUG with a running count. The turn evidence records it once.
func (e turnEmitter) observeSafetyBuffering(params json.RawMessage) {
	e.signals.safetyBuffering++
	if e.signals.safetyBuffering > 1 {
		e.log.Debug("codex: provider safety buffering updated", e.coordinates("count", e.signals.safetyBuffering)...)
		return
	}
	e.log.Info("codex: provider safety buffering updated", e.coordinates("receipt", true, "count", 1,
		"params_bytes", len(params), "params_shape", payloadShape(params))...)
	e.record("safety_buffering_updated")
}

// payloadShape describes a JSON object without its string content:
// key=true|false|<number>|string(<len>)|object|array|null, sorted by key.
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
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, providerSentence(key)+"="+valueShape(fields[key]))
	}
	return strings.Join(parts, " ")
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
