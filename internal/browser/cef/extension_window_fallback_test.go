//go:build windows || darwin || linux

package cef

import (
	"bytes"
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
