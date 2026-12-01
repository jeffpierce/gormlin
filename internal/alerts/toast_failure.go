package alerts

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	toastOutageWarnAttempts = 3
	toastOutageWarnAfter    = 30 * time.Second
)

type toastSendOutage struct {
	cause    string
	started  time.Time
	attempts int
	warned   bool
}

func (d *ToastDelivery) noteToastFailure(event seam.AlertEvent, notice ToastNotice, err error, cause string, now time.Time) {
	raw := err.Error()
	if d.toastOutage.attempts == 0 {
		d.toastOutage.started = now
	}
	// A changed native error message is diagnostic detail, not a new sink
	// outage. Keep the retry threshold attached to the sink's down interval.
	d.toastOutage.cause = cause
	d.toastOutage.attempts++
	duration := now.Sub(d.toastOutage.started)
	d.log.Debug("alerts toast send failed", "module", "alerts", "event_id", event.ID, "event_kind", event.EventKind,
		"toast_tag", notice.Tag(), "error_type", "native_sink", "cause", cause, "error", raw,
		"attempt_count", d.toastOutage.attempts, "duration_ms", duration.Milliseconds(),
		"effect", "this toast was not shown; in-app alert still shows")
	if !d.toastOutage.warned && (d.toastOutage.attempts >= toastOutageWarnAttempts || duration >= toastOutageWarnAfter) {
		d.toastOutage.warned = true
		d.log.Warn("alerts toast failed", "module", "alerts", "event_id", event.ID, "event_kind", event.EventKind,
			"toast_tag", notice.Tag(), "error_type", "native_sink", "cause", cause,
			"attempt_count", d.toastOutage.attempts, "duration_ms", duration.Milliseconds(),
			"operator_action", "Check Windows notification settings; Gormlin will retry automatically.",
			"effect", "OS toast delivery is failing; in-app alerts still show")
	}
}

func (d *ToastDelivery) noteToastSuccess(event seam.AlertEvent, notice ToastNotice, now time.Time) {
	outage := d.toastOutage
	d.toastOutage = toastSendOutage{}
	if !outage.warned {
		return
	}
	d.log.Info("alerts toast outage recovered", "module", "alerts", "receipt", true, "event_id", event.ID,
		"event_kind", event.EventKind, "toast_tag", notice.Tag(), "cause", outage.cause,
		"attempt_count", outage.attempts, "duration_ms", now.Sub(outage.started).Milliseconds(),
		"effect", "native toast delivery resumed")
}

var clixmlEscape = regexp.MustCompile("_x([[:xdigit:]]{4})_")

// nativeToastCause extracts the decoded native error message from PowerShell's
// CLIXML stderr. Raw process output remains available on the DEBUG record.
func nativeToastCause(raw string) string {
	if !strings.Contains(raw, "#< CLIXML") {
		return raw
	}
	start := strings.Index(raw, "<Objs")
	if start < 0 {
		return "PowerShell returned an unreadable CLIXML error."
	}
	decoder := xml.NewDecoder(strings.NewReader(raw[start:]))
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		element, ok := token.(xml.StartElement)
		if !ok || element.Name.Local != "S" || !hasCLIXMLErrorLabel(element.Attr) {
			continue
		}
		var record string
		if decoder.DecodeElement(&record, &element) == nil {
			record = decodeCLIXMLEscapes(record)
			return plainPowerShellCause(record)
		}
	}
	return "PowerShell returned a CLIXML error without a readable message."
}

func hasCLIXMLErrorLabel(attrs []xml.Attr) bool {
	for _, attr := range attrs {
		if attr.Name.Local == "S" && attr.Value == "Error" {
			return true
		}
	}
	return false
}

func decodeCLIXMLEscapes(text string) string {
	return clixmlEscape.ReplaceAllStringFunc(text, func(encoded string) string {
		value, err := strconv.ParseUint(encoded[2:6], 16, 16)
		if err != nil {
			return encoded
		}
		return string(rune(value))
	})
}

func plainPowerShellCause(record string) string {
	record = strings.TrimSpace(record)
	line := strings.SplitN(record, "\r", 2)[0]
	line = strings.SplitN(line, "\n", 2)[0]
	if _, message, ok := strings.Cut(line, ": \""); ok {
		// Windows splits the record over several Error elements and puts the
		// closing quote alone in a later one (seen 2026-11-30 20:33 PT), so the
		// first line often has no closing quote: the message is still the cause.
		if end := strings.LastIndex(message, "\""); end >= 0 {
			message = message[:end]
		}
		if message = strings.TrimSpace(message); message != "" {
			return message
		}
	}
	if line == "" {
		return "PowerShell reported an empty toast error."
	}
	return line
}
