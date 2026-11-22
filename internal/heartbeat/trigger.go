package heartbeat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxTriggerServerBytes = 256
	maxTriggerURIBytes    = 2048
)

// normalizeTrigger checks one trigger and returns the form that is saved:
// server trimmed, while_busy "" saved as drop. Server and uri must be valid
// UTF-8 because settings.json would otherwise rewrite them and a saved
// schedule would stop matching its notices after a restart.
func normalizeTrigger(t seam.HeartbeatTrigger) (seam.HeartbeatTrigger, error) {
	t.Server = strings.TrimSpace(t.Server)
	switch {
	case t.Kind != seam.HeartbeatTriggerMCPResource:
		return t, errors.New("heartbeat: trigger.kind must be mcp_resource")
	case t.Server == "" || len(t.Server) > maxTriggerServerBytes || !utf8.ValidString(t.Server):
		return t, errors.New("heartbeat: trigger.server must be an MCP server name of 1 to 256 bytes")
	case t.URI == "" || len(t.URI) > maxTriggerURIBytes || !utf8.ValidString(t.URI) || strings.ContainsFunc(t.URI, unicode.IsControl):
		return t, errors.New("heartbeat: trigger.uri must be 1 to 2048 bytes of UTF-8 with no control characters")
	case t.MinGapSeconds < 0 || t.MinGapSeconds > seam.HeartbeatTriggerMaxMinGapSeconds:
		return t, errors.New("heartbeat: trigger.min_gap_seconds must be from 0 to 86400")
	}
	switch t.WhileBusy {
	case "":
		t.WhileBusy = seam.HeartbeatWhileBusyDrop
	case seam.HeartbeatWhileBusyDrop, seam.HeartbeatWhileBusyHold:
	default:
		return t, errors.New("heartbeat: trigger.while_busy must be drop or hold (empty is drop)")
	}
	return t, nil
}

func cloneTrigger(t *seam.HeartbeatTrigger) *seam.HeartbeatTrigger {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

// uriFields names a resource uri in a log line by its scheme and a short
// hash, because a uri can carry private data. Same shape as the MCP client's
// receipts (internal/mcpclient/offers_receipt.go), so one uri correlates
// across both modules.
func uriFields(uri string) []any {
	scheme := "none"
	if parsed, err := url.Parse(uri); err == nil && parsed.Scheme != "" {
		scheme = strings.ToLower(parsed.Scheme)
	}
	if len(scheme) > 32 || strings.ContainsFunc(scheme, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.')
	}) {
		scheme = "unreadable"
	}
	sum := sha256.Sum256([]byte(uri))
	return []any{"uri_scheme", scheme, "uri_hash", hex.EncodeToString(sum[:6])}
}

// timingFields is what a schedule log line says about its timing: the
// trigger (kind, server, uri, min gap, while_busy) for a trigger schedule,
// the interval and cron (and the zone cron is read in) otherwise.
func timingFields(item *seam.HeartbeatSchedule) []any {
	if t := item.Trigger; t != nil {
		out := []any{"timing", "trigger", "trigger_kind", string(t.Kind), "server", t.Server}
		out = append(out, uriFields(t.URI)...)
		return append(out, "min_gap_seconds", t.MinGapSeconds, "while_busy", string(t.WhileBusy))
	}
	return []any{"interval_seconds", item.IntervalSeconds, "cron", item.Cron, "zone", time.Local.String()}
}
