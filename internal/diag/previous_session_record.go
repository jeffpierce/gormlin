package diag

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// sessionRecord is the head of one log line the previous-session scan reads.
// pid and windowOwner come from the diag-sinks boot receipt; role from the
// post-sink single-instance boot receipt.
type sessionRecord struct {
	time                                        time.Time
	msg, session, stage, dispatchID, kind, role string
	pid                                         int
	windowOwner                                 bool
	line                                        []byte
}

func parseSessionRecord(line []byte) (sessionRecord, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return sessionRecord{}, false
	}
	if trimmed[0] == '{' {
		var head struct {
			Time        time.Time `json:"time"`
			Msg         string    `json:"msg"`
			Session     string    `json:"session_id"`
			Stage       string    `json:"stage"`
			DispatchID  string    `json:"dispatch_id"`
			Role        string    `json:"role"`
			PID         int       `json:"pid"`
			WindowOwner bool      `json:"window_owner"`
		}
		// A numeric dispatch_id (the CEF command queue's), a string pid or any
		// other type mismatch spoils that field only; the rest still decodes.
		if err := json.Unmarshal(trimmed, &head); err != nil {
			var typeErr *json.UnmarshalTypeError
			if !errors.As(err, &typeErr) {
				return sessionRecord{}, false
			}
		}
		return sessionRecord{time: head.Time, msg: head.Msg, session: head.Session, stage: head.Stage,
			dispatchID: head.DispatchID, role: head.Role, pid: head.PID, windowOwner: head.WindowOwner,
			kind: "json", line: trimmed}, true
	}
	fields, ok := parseTextFields(string(trimmed))
	if !ok {
		return sessionRecord{}, false
	}
	when, _ := time.Parse(time.RFC3339Nano, fields["time"])
	pid, _ := strconv.Atoi(fields["pid"])
	return sessionRecord{time: when, msg: fields["msg"], session: fields["session_id"], stage: fields["stage"],
		dispatchID: fields["dispatch_id"], role: fields["role"], pid: pid, windowOwner: fields["window_owner"] == "true",
		kind: "text", line: trimmed}, true
}

// recordAttrs flattens one record for the boot receipt. Nested objects become
// dotted keys one level deep; non-string scalars keep their JSON text.
func recordAttrs(rec sessionRecord) map[string]string {
	attrs := make(map[string]string)
	keep := func(key, value string) {
		switch key {
		case "time", "level", "msg", "session_id", "receipt":
			return
		}
		if sensitiveKey(key) || bodyKey(key) || len(attrs) >= maxOpenDispatchAttrs {
			return
		}
		attrs[key] = bound(value, MaxDiagnosticValue)
	}
	if rec.kind == "text" {
		fields, _ := parseTextFields(string(rec.line))
		for key, value := range fields {
			keep(key, value)
		}
		return attrs
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(rec.line, &raw) != nil {
		return attrs
	}
	for key, value := range raw {
		var nested map[string]json.RawMessage
		if len(value) > 0 && value[0] == '{' && json.Unmarshal(value, &nested) == nil {
			for child, childValue := range nested {
				keep(key+"."+child, rawScalar(childValue))
			}
			continue
		}
		keep(key, rawScalar(value))
	}
	return attrs
}

func rawScalar(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	return string(value)
}
