package cef

import "testing"

func TestPageClientPixels(t *testing.T) {
	// 125% shell zoom is already included in the 2560-DIP shell layout.
	stage := Rect{X: 1161, Y: 283, W: 1399, H: 1108}
	for dpi, want := range map[uint32]Rect{
		96:  stage,
		144: {X: 1742, Y: 425, W: 2098, H: 1662},
	} {
		if got, err := pageClientPixels(stage, dpi); err != nil || got != want {
			t.Fatalf("%d DPI: got %+v, %v; want %+v", dpi, got, err, want)
		}
	}
	if _, err := pageClientPixels(stage, 0); err == nil {
		t.Fatal("missing parent DPI accepted")
	}
	if _, err := pageClientPixels(Rect{W: 1<<31 - 1}, 144); err == nil {
		t.Fatal("overflowing page width accepted")
	}
}
