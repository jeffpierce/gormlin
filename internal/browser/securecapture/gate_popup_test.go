package securecapture

import "testing"

// A popup window's protection is its own: neither its opener's nor another
// popup's stands in for it, and it says nothing about its opener.
func TestPopupProtectionIsItsOwn(t *testing.T) {
	g, _, changes := newTestGate("windows")
	popup := Observation{Surface: SurfacePopupWindow, Handle: 7, BrowserID: 41, WindowFound: true, Applied: true, Readback: 0x11}
	want := func(when string, protected, withheld bool) {
		t.Helper()
		if p, w := g.PopupProtected(41), g.PopupWithheld(41); p != protected || w != withheld {
			t.Fatalf("%s: protected=%t withheld=%t, want %t %t", when, p, w, protected, withheld)
		}
	}
	g.Observe(winOK)
	want("only the opener protected", false, false)
	g.Observe(popup)
	g.Observe(winFail)
	want("opener withheld", true, false)
	if g.TopLevelConfirmed() {
		t.Fatal("a protected popup proved the top-level window")
	}
	other := popup
	other.BrowserID, other.Readback = 42, 0
	g.Observe(other)
	want("another popup withheld", true, false)
	popup.Readback = 0
	g.Observe(popup)
	want("withheld", false, true)
	before := len(*changes)
	popup.Readback = 0x11
	g.Observe(popup)
	want("protected again", true, false)
	if got := *changes; len(got) != before+1 || got[before].Withheld || got[before].BrowserID != 41 {
		t.Fatalf("no change for the popup that came back: %+v", got)
	}
	g.ForgetPopup(41)
	want("closed", false, false)
	for _, goos := range []string{"darwin", "linux"} {
		free, _, _ := newTestGate(goos)
		free.Observe(popup)
		if !free.PopupProtected(41) || free.PopupWithheld(41) || !free.TopLevelConfirmed() {
			t.Fatalf("%s withholds a popup", goos)
		}
	}
}
