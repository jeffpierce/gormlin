package managedbroker

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/diag"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// processObservationDetail returns bounded, credential-free fields for one
// process-level notice so the log says what Codex reported, not just that it
// reported something. warn marks notices that change what the user gets:
// warnings, deprecations, and rate limits that are reached or nearly so.
func processObservationDetail(method string, params []byte) (bool, []any) {
	switch method {
	case "warning", "configWarning", "deprecationNotice", "windows/worldWritableWarning":
		var notice struct {
			Message  string  `json:"message"`
			Summary  string  `json:"summary"`
			Details  *string `json:"details"`
			ThreadID *string `json:"threadId"`
		}
		_ = json.Unmarshal(params, &notice)
		attrs := []any{"provider_message", noticeText(notice.Message + " " + notice.Summary)}
		if notice.Details != nil {
			attrs = append(attrs, "provider_details", noticeText(*notice.Details))
		}
		if notice.ThreadID != nil {
			attrs = append(attrs, "thread_id", noticeText(*notice.ThreadID))
		}
		return true, attrs
	case "account/rateLimits/updated":
		return rateLimitDetail(params)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(params, &keys)
	names := make([]string, 0, len(keys))
	for key := range keys {
		names = append(names, noticeText(key))
	}
	sort.Strings(names)
	return false, []any{"param_keys", strings.Join(names, ",")}
}

type rateWindow struct {
	UsedPercent        int    `json:"usedPercent"`
	WindowDurationMins *int64 `json:"windowDurationMins"`
	ResetsAt           *int64 `json:"resetsAt"`
}

func rateLimitDetail(params []byte) (bool, []any) {
	var wire struct {
		RateLimits struct {
			LimitID              *string     `json:"limitId"`
			PlanType             *string     `json:"planType"`
			RateLimitReachedType *string     `json:"rateLimitReachedType"`
			Primary              *rateWindow `json:"primary"`
			Secondary            *rateWindow `json:"secondary"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(params, &wire) != nil {
		return false, []any{"rate_limits", "unqualified"}
	}
	limits := wire.RateLimits
	attrs := []any{}
	warn := limits.RateLimitReachedType != nil
	for _, field := range []struct {
		name  string
		value *string
	}{{"limit_id", limits.LimitID}, {"plan_type", limits.PlanType}, {"limit_reached", limits.RateLimitReachedType}} {
		if field.value != nil {
			attrs = append(attrs, field.name, noticeText(*field.value))
		}
	}
	for _, window := range []struct {
		name  string
		value *rateWindow
	}{{"primary", limits.Primary}, {"secondary", limits.Secondary}} {
		if window.value == nil {
			continue
		}
		attrs = append(attrs, window.name+"_used_percent", window.value.UsedPercent)
		if window.value.WindowDurationMins != nil {
			attrs = append(attrs, window.name+"_window_minutes", *window.value.WindowDurationMins)
		}
		if window.value.ResetsAt != nil {
			attrs = append(attrs, window.name+"_resets_at_unix", *window.value.ResetsAt)
		}
		warn = warn || window.value.UsedPercent >= 90
	}
	return warn, attrs
}

var noticeURL = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"']+`)

func noticeText(s string) string {
	// Strip URL credentials before generic redaction can make the URL invalid.
	s = noticeURL.ReplaceAllStringFunc(s, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return "<redacted-url>"
		}
		u.User, u.RawQuery, u.Fragment, u.RawFragment = nil, "", "", ""
		u.ForceQuery = false
		return u.String()
	})
	s, _ = diag.RedactText(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 400 {
		cut := 400
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}
