//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
)

func TestExtensionWindowFallbackRetainsOpenFailure(t *testing.T) {
	var out bytes.Buffer
	h := Host{log: slog.New(slog.NewJSONHandler(&out, nil))}
	err := &ExtensionWindowOpenError{Cause: errors.New("restore active tab presentation: restore geometry superseded"), PresentationAttempts: 3}
	h.extensionWindowFallback(7, "", "tab_open_failed", "replacement", "native_browser_closed", "private", "", 0, err, nil)
	var receipt struct {
		Error    string `json:"error"`
		Attempts int    `json:"presentation_attempts"`
		Effect   string `json:"effect"`
	}
	if parseErr := json.Unmarshal(out.Bytes(), &receipt); parseErr != nil {
		t.Fatal(parseErr)
	}
	if receipt.Error != err.Cause.Error() || receipt.Attempts != 3 || receipt.Effect != "native_browser_closed" {
		t.Fatalf("unexpected fallback receipt: %s", out.String())
	}
}

func TestNormalExtensionWindowFallbackWithholdsRestore(t *testing.T) {
	host := &Host{}
	openFailure := errors.New("replacement load failed")
	closeFailure := errors.New("replacement close declined")
	called := false
	replacement := ExtensionWindowReplacement{TabID: "replacement", Rollback: func(_ context.Context, cause error) error {
		called = true
		if cause != openFailure {
			t.Fatalf("rollback cause = %v, want %v", cause, openFailure)
		}
		return closeFailure
	}}
	effect, err := host.settleExtensionWindowFallback(BrowserKey{}, false, replacement, "tab_open_failed", openFailure)
	if !called || effect != "native_window_restore_withheld" || !errors.Is(err, closeFailure) {
		t.Fatalf("rollback called=%t, fallback effect=%q, cleanup error=%v", called, effect, err)
	}

	called = false
	effect, err = host.settleExtensionWindowFallback(BrowserKey{}, false, replacement, "native_close_timeout", context.DeadlineExceeded)
	if called || effect != "native_window_restore_withheld" || err != nil {
		t.Fatalf("native close pending: rollback called=%t, fallback effect=%q, cleanup error=%v", called, effect, err)
	}
}
