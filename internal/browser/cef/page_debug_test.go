//go:build windows || darwin || linux

package cef

import (
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"
)

func pageDebugTestAttrs(args ...any) map[string]any {
	var record slog.Record
	record.Add(args...)
	attrs := make(map[string]any)
	record.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	return attrs
}

func TestPageConsoleDebugRedactsBeforeUTF8Bound(t *testing.T) {
	text := "card 4111-1111-1111-1234 Bearer fake_bearer_value " +
		"secret=private_value cvv=987 https://person:password@site.test/checkout?token=query_value " +
		strings.Repeat("漢", pageLogTextLimit)
	a := pageDebugTestAttrs(consoleMessageAttrs(true, 3, 42, text,
		"https://site.test/script.js?credential=source_value")...)
	got := a["text"].(string)
	if len(got) > pageLogTextLimit || !utf8.ValidString(got) || !strings.HasSuffix(got, pageLogTruncated) {
		t.Fatalf("console text was not bounded on a UTF-8 boundary: %d bytes", len(got))
	}
	for _, secret := range []string{"4111", "fake_bearer_value", "private_value", "987", "person:", "password@", "query_value"} {
		if strings.Contains(got, secret) {
			t.Errorf("console text exposed %q", secret)
		}
	}
	if !strings.Contains(got, "card ending 1234") || !strings.Contains(got, "cvv=<redacted>") || a["console_level"] != "warning" || a["line"] != int64(42) ||
		strings.Contains(a["source"].(string), "source_value") {
		t.Fatalf("unexpected console attrs %v", a)
	}
}

func TestPageDebugPrivateDetailsWithheld(t *testing.T) {
	owner := pageLogOwner{handle: 5, kind: pageLogPrivate}
	a := pageDebugTestAttrs(append(owner.attrs(32), consoleMessageAttrs(false, 2, 17, "sensitive message", "https://private.test")...)...)
	if a["handle"] != Handle(5) || a["private"] != true || a["detail_withheld"] != true {
		t.Fatalf("unexpected private attrs %v", a)
	}
	for _, key := range []string{"source", "text", "line", "tab_url", "untrusted"} {
		if _, exists := a[key]; exists {
			t.Errorf("private attrs included %q", key)
		}
	}
}

func TestPagePopupDebugDecisionAttrs(t *testing.T) {
	target := "https://user:pass@site.test/pay?" + strings.Repeat("field=long_value&", 80) + "#private"
	a := pageDebugTestAttrs(popupDecisionAttrs(true, 17, DispositionNewPopup, 1, "refused", "popup_capacity_exhausted", target)...)
	if a["popup_id"] != int64(17) || a["disposition"] != "new_popup" || a["user_gesture"] != true ||
		a["decision"] != "refused" || a["cause"] != "popup_capacity_exhausted" {
		t.Fatalf("unexpected popup attrs %v", a)
	}
	got := a["target_url"].(string)
	base, query, _ := strings.Cut(got, "?")
	if base != "https://site.test/pay" || len(query) > pageLogQueryLimit || !strings.HasSuffix(query, pageLogTruncated) ||
		strings.Contains(query, "long_value") || strings.Contains(query, "#private") {
		t.Fatalf("unexpected popup URL %q", got)
	}

	private := pageDebugTestAttrs(popupDecisionAttrs(false, 17, DispositionNewPopup, 1, "blocked", "user_setting", target)...)
	if private["target_url"] != nil || private["decision"] != "blocked" || private["cause"] != "user_setting" {
		t.Fatalf("unexpected private popup attrs %v", private)
	}
}
