package conversation

import (
	"encoding/json"
	"strconv"
)

// envReader is the few JSON tokens an envelope uses: flat keys with string or
// integer values.
type envReader struct {
	b []byte
	i int
}

func (r *envReader) space() {
	for r.i < len(r.b) && (r.b[r.i] == ' ' || r.b[r.i] == '\t' || r.b[r.i] == '\r') {
		r.i++
	}
}

func (r *envReader) expect(c byte) bool {
	r.space()
	if r.i < len(r.b) && r.b[r.i] == c {
		r.i++
		return true
	}
	return false
}

func (r *envReader) str() (string, bool) {
	r.space()
	if r.i >= len(r.b) || r.b[r.i] != '"' {
		return "", false
	}
	start, escaped := r.i, false
	for r.i++; r.i < len(r.b); r.i++ {
		switch r.b[r.i] {
		case '\\':
			escaped = true
			r.i++
		case '"':
			r.i++
			raw := r.b[start:r.i]
			if !escaped {
				return string(raw[1 : len(raw)-1]), true
			}
			var out string
			return out, json.Unmarshal(raw, &out) == nil
		}
	}
	return "", false
}

func (r *envReader) integer() (int64, bool) {
	r.space()
	start := r.i
	for r.i < len(r.b) && (r.b[r.i] == '-' || r.b[r.i] >= '0' && r.b[r.i] <= '9') {
		r.i++
	}
	n, err := strconv.ParseInt(string(r.b[start:r.i]), 10, 64)
	return n, err == nil
}

// parseLineEnv reads the envelope from the start of a line. A line whose
// fixed fields do not come first, or whose identity is not this transcript's,
// is not an envelope: the caller declines and the file is parsed.
func parseLineEnv(prefix []byte, conversationID, transcriptID string) (lineEnv, bool) {
	var e lineEnv
	r := envReader{b: prefix}
	var version int64 = -1
	var conv, transcript string
	if !r.expect('{') {
		return e, false
	}
	var sawAt, ok bool
	for done := false; !done; {
		key, keyOK := r.str()
		if !keyOK || !r.expect(':') {
			return e, false
		}
		switch key {
		case "version":
			version, ok = r.integer()
		case "conversation_generation":
			e.gen, ok = r.integer()
		case "entry_id":
			e.entryID, ok = r.str()
		case "kind":
			e.kind, ok = r.str()
		case "conversation_id":
			conv, ok = r.str()
		case "transcript_id":
			transcript, ok = r.str()
		case "operation_id":
			e.op, ok = r.str()
		case "role":
			e.role, ok = r.str()
		case "at":
			_, ok = r.str()
			sawAt = ok
		case "fact":
			e.fact, ok = r.str()
			done = true
		case "message":
			ok = r.message(&e)
			done = true
		default:
			ok, done = true, true
		}
		if !ok {
			return e, false
		}
		if !done && !r.expect(',') {
			return e, false
		}
	}
	valid := version == transcriptFileVersion && conv == conversationID && transcript == transcriptID &&
		e.entryID != "" && e.kind != "" && sawAt
	if e.kind == "message" {
		valid = valid && e.messageID != ""
	}
	return e, valid
}

// message reads the leading fields of a message body: its id, generation, role
// and operation, which must agree with the envelope's as validation requires.
func (r *envReader) message(e *lineEnv) bool {
	if !r.expect('{') {
		return false
	}
	var gen int64
	var role, op string
	for {
		key, ok := r.str()
		if !ok || !r.expect(':') {
			return false
		}
		switch key {
		case "message_id":
			e.messageID, ok = r.str()
		case "conversation_generation":
			gen, ok = r.integer()
		case "role":
			role, ok = r.str()
		case "operation_id":
			op, ok = r.str()
		case "conversation_id", "outcome", "created_at":
			_, ok = r.str()
		default:
			// An operation stated only on the message is the line's operation, as
			// decodeTranscriptLine settles it on a full decode.
			agrees := e.messageID != "" && gen == e.gen && role == e.role && (op == e.op || op == "" || e.op == "")
			if e.op == "" {
				e.op = op
			}
			return agrees
		}
		if !ok || !r.expect(',') {
			return false
		}
	}
}
