package main

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func TestBrowserStageUsesDIPButWindowRegionUsesDevicePixels(t *testing.T) {
	const dpr = 2.0
	if scale := browserStageScale(dpr); scale != 1 {
		t.Fatalf("CEF Views bounds scale = %v, want DIP scale 1", scale)
	}
	// App zoom scales CSS pixels to CEF DIP; DPR already contains that zoom
	// for physical HWND regions and must not have it applied a second time.
	const zoom = 1.25
	if scale := browserStageScale(dpr*zoom, zoom); scale != zoom {
		t.Fatalf("zoomed CEF Views scale = %v, want %v", scale, zoom)
	}
	if scale := browserWindowRegionScale(dpr*zoom, zoom); scale != dpr*zoom {
		t.Fatalf("zoomed HWND region scale = %v, want %v", scale, dpr*zoom)
	}
	ev := bridge.StageRectEvent{
		X: 10, Y: 20, W: 100, H: 80, DPR: dpr,
		Occlusions: []bridge.StageRectOcclusion{{X: 20, Y: 30, W: 30, H: 10}},
	}
	rects := stageOcclusions(ev, cef.Rect{X: 10, Y: 20, W: 100, H: 80})
	if len(rects) != 1 || rects[0] != (cef.OcclusionRect{X: 20, Y: 20, Width: 60, Height: 20}) {
		t.Fatalf("native occlusion = %+v, want physical client pixels", rects)
	}
}
