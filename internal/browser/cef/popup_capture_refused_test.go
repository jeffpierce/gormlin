//go:build windows || darwin || linux

package cef

import "testing"

// A Secure popup retired unshown by the capture gate is a refusal, never a
// window error or a cap refusal, so its receipt names the real cause.
func TestPopupRefusedCaptureWithheldDecodes(t *testing.T) {
	got := decodePopupEvent(EventPopupRefused, "https://example.test/", int64(int32(-1<<31)))
	if !got.CaptureWithheld || got.WindowError != -1 || got.TrackedAt != -1 || got.URL != "https://example.test/" {
		t.Fatalf("capture-withheld refusal decoded as %+v", got)
	}
	win := decodePopupEvent(EventPopupRefused, "", -6) // -(ERROR_ACCESS_DENIED)-1
	if win.CaptureWithheld || win.WindowError != 5 {
		t.Fatalf("window-error refusal decoded as %+v", win)
	}
	capped := decodePopupEvent(EventPopupRefused, "", 16)
	if capped.CaptureWithheld || capped.WindowError != -1 || capped.TrackedAt != 16 {
		t.Fatalf("cap refusal decoded as %+v", capped)
	}
}
