//go:build windows || darwin || linux

package cef

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
)

const (
	pageLogTextLimit  = 1024
	pageLogQueryLimit = 256
	pageLogTruncated  = "…[truncated]"
)

var (
	pageLogCardSeparators = strings.NewReplacer(" ", "", "-", "")
	pageLogCard           = regexp.MustCompile(`[0-9]+(?:[ -]+[0-9]+)*`)
	pageLogURLInText      = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp)://[^\s"'<>]+`)
	pageLogSecret         = regexp.MustCompile(`(?i)(["']?\b(?:[\w-]*(?:password|passwd|token|secret)[\w-]*|api[-_]?key|cvv|cvc|pin)\b["']?\s*[:=]\s*)("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;&}\]]+)`)
)

func pageLogBound(value string, limit int) string {
	value = strings.ToValidUTF8(value, "\uFFFD")
	if len(value) <= limit {
		return value
	}
	end := limit - len(pageLogTruncated)
	for !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + pageLogTruncated
}

func pageLogCredentials(value string) string {
	value, _ = diag.RedactOperatorSummary(value)
	value = pageLogSecret.ReplaceAllString(value, "$1<redacted>")
	return pageLogCard.ReplaceAllStringFunc(value, func(run string) string {
		digits := pageLogCardSeparators.Replace(run)
		if len(digits) > 19 {
			return "[long digit run redacted]"
		}
		if len(digits) >= 13 {
			return "[card ending " + digits[len(digits)-4:] + "]"
		}
		return run
	})
}

func pageLogText(value string) string {
	value = pageLogURLInText.ReplaceAllStringFunc(value, pageLogURL)
	return pageLogBound(pageLogCredentials(value), pageLogTextLimit)
}

func pageLogURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[invalid URL withheld]"
	}
	if u.Opaque != "" || (u.Scheme != "" && u.Host == "") {
		if u.Scheme == "about" && u.Opaque == "blank" {
			return "about:blank"
		}
		return u.Scheme + ":[detail withheld]"
	}
	u.User, u.Fragment, u.RawFragment = nil, "", ""
	u.Path, u.RawPath = pageLogCredentials(u.Path), ""
	query := u.RawQuery
	u.RawQuery, u.ForceQuery = "", false
	base := pageLogBound(u.String(), pageLogTextLimit-pageLogQueryLimit-1)
	if query == "" {
		return base
	}
	var safe strings.Builder
	for _, field := range strings.Split(query, "&") {
		if safe.Len() >= pageLogQueryLimit {
			break
		}
		if safe.Len() != 0 {
			safe.WriteByte('&')
		}
		key, _, hasValue := strings.Cut(field, "=")
		key, err = url.QueryUnescape(key)
		if err == nil && hasValue {
			safe.WriteString(url.QueryEscape(pageLogCredentials(key)))
			safe.WriteByte('=')
		}
		safe.WriteString("[redacted]")
	}
	return base + "?" + pageLogBound(safe.String(), pageLogQueryLimit)
}
