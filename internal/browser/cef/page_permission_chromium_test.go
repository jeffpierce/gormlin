//go:build windows

package cef

import (
	"strings"
	"testing"
)

// Stored rule names must reach the Chromium preference that holds the same
// decision, or a reset misses it (witness fh50: location, notifications).
func TestPagePermissionChromiumMapping(t *testing.T) {
	want := map[string]string{
		"location":           "geolocation",
		"notifications":      "notifications",
		"camera":             "media_stream_camera",
		"microphone":         "media_stream_mic",
		"clipboard":          "clipboard",
		"multiple_downloads": "automatic_downloads",
		"window_management":  "window_placement",
		"storage_access":     "storage_access",
		"disk_quota":         "none",
		"screen_capture":     "none",
	}
	got := map[string]string{}
	for _, e := range append(kindInfo(promptPermissionNames[:], 0), kindInfo(mediaPermissionNames[:], 1)...) {
		name, value, _ := strings.Cut(e, "=")
		pref, _, _ := strings.Cut(value, "(")
		got[name] = pref
	}
	for name, pref := range want {
		if got[name] != pref {
			t.Errorf("%s maps to %q, want %q", name, got[name], pref)
		}
	}
	for _, name := range promptPermissionNames {
		media, bit, ok := pagePermissionBit(name)
		if !ok || media || promptPermissionNames[bit] != name {
			t.Errorf("pagePermissionBit(%q) = %v,%d,%v", name, media, bit, ok)
		}
	}
}
