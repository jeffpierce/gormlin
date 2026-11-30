package diag

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitRowKeys are the unit event's keys a Recent problems row is built from.
// They rank with the legacy priority keys so a wide event cannot crowd them
// out of a row's bounded attributes.
var unitRowKeys = []string{seam.KeyUnitKind, seam.KeyOutcome, seam.KeyEffectState,
	"cause.code", "cause.type", "cause.source", "cause.detail", "event_id", KeyCauseEventID, alsoEndedKey}

func unitRowKey(key string) bool {
	for _, k := range unitRowKeys {
		if key == k {
			return true
		}
	}
	return false
}

// projectUnitRow turns a canonical unit event's row into a readable one. The
// event writes one message for every unit (UnitEventMessage) and its cause as
// a nested group, so without this a row reads "Unit end" with no cause: the
// row fields only take the legacy flat keys. The message becomes what ended
// and how ("message.send failed"), the error type the cause's type, and the
// cause "CODE: detail", which the Recent problems view already splits. A
// value the record already gave in a flat key is kept. Every other row,
// including an old flat record, is left exactly as it was.
func projectUnitRow(e *Entry) {
	if e.Message != UnitEventMessage {
		return
	}
	a := e.Attrs
	kind, outcome := a[seam.KeyUnitKind], a[seam.KeyOutcome]
	if kind == "" && outcome == "" {
		return
	}
	e.unitEvent = true
	if detail, ok := a["cause.detail"]; ok {
		a["cause.detail"], _ = RedactOperatorSummary(detail)
	}
	msg := strings.TrimSpace(kind + " " + outcome)
	if a[seam.KeyEffectState] == string(seam.EffectUnknown) {
		msg += "; effect unknown"
	}
	e.Message = bound(msg, MaxDiagnosticValue)
	if e.ErrorType == "" {
		e.ErrorType = firstAttr(a, "cause.type", "cause.source")
	}
	if e.Cause == "" {
		cause := firstAttr(a, "cause.detail", "cause.type")
		if code := a["cause.code"]; code != "" && cause != "" {
			cause = code + ": " + cause
		} else if code != "" {
			cause = code
		}
		// The event scrubbed its cause when it was written; a row read back from
		// a file is scrubbed again, with the same operator-summary rules, since
		// the file is not this process's word and may predate them.
		cause, _ = RedactOperatorSummary(cause)
		e.Cause = bound(cause, MaxDiagnosticValue)
	}
}

// causeMembers are the members a unit event's cause group writes as text
// (causeGroup); an imported "cause.*" key outside them is not kept, since a
// file this process did not write may carry anything under that prefix.
var causeMembers = map[string]bool{"code": true, "source": true, "type": true,
	"phase": true, "retryability": true, "detail": true}

// importedKey says an attribute read back from a log file may be kept: not
// a time, level or message, not a credential or body key, and, under
// "cause.", only a canonical member.
func importedKey(key string) bool {
	switch key {
	case "time", "level", "msg":
		return false
	}
	if sensitiveKey(key) || bodyKey(key) {
		return false
	}
	if member, isCause := strings.CutPrefix(key, "cause."); isCause {
		return causeMembers[member]
	}
	return true
}

// nestedCauseAttrs reads a JSON-line record's nested cause object into the
// dotted keys a live row gets from its group ("cause.detail"). Only the
// canonical string members are kept. It reports false when raw is not an
// object, which leaves a legacy flat "cause" string to the caller.
func nestedCauseAttrs(dst map[string]string, raw json.RawMessage) bool {
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil {
		return false
	}
	for k, v := range members {
		var text string
		key := "cause." + k
		if !importedKey(key) || json.Unmarshal(v, &text) != nil {
			continue
		}
		dst[key] = importedValue(key, text)
	}
	return true
}

// importedValue is an attribute read back from a log file, bounded for the
// ring. A cause ("cause", "cause.*", "error") is scrubbed with the
// operator-summary rules first, on a pre-cut that leaves no partial token, so
// the clip can never leave a fragment the scrub would have caught whole.
func importedValue(key, text string) string {
	if key == "cause" || key == "error" || strings.HasPrefix(key, "cause.") {
		text, _ = RedactOperatorSummary(closeOpenEncodedString(preCut(text, 8*MaxDiagnosticValue)))
	}
	return bound(text, MaxDiagnosticValue)
}
