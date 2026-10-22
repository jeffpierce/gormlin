package main

import (
	"math"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// The shell reports CSS-pixel boxes. CEF Views positions BrowserViews in DIP
// on every platform; Chromium applies the device-pixel transform internally.
func browserStageScale(dpr float64, applied ...float64) float64 {
	if len(applied) > 0 {
		return applied[0]
	}
	_ = dpr
	return 1
}

// The Windows HWND region is separate from CEF Views geometry and consumes
// physical client pixels. macOS's CEF occlusion path remains in DIP.
func browserWindowRegionScale(dpr float64, applied ...float64) float64 {
	if runtime.GOOS == "darwin" {
		return browserStageScale(dpr, applied...)
	}
	return dpr
}

func stageOcclusions(ev bridge.StageRectEvent, rect cef.Rect, applied ...float64) []cef.OcclusionRect {
	if len(ev.Occlusions) == 0 || rect.W <= 0 || rect.H <= 0 {
		return nil
	}
	out := make([]cef.OcclusionRect, 0, len(ev.Occlusions))
	scale := browserWindowRegionScale(ev.DPR, applied...)
	for _, occlusion := range ev.Occlusions {
		left := nativeStagePixel((occlusion.X - ev.X) * scale)
		top := nativeStagePixel((occlusion.Y - ev.Y) * scale)
		width := nativeStagePixel(occlusion.W * scale)
		height := nativeStagePixel(occlusion.H * scale)
		if runtime.GOOS == "darwin" {
			left = nativeStagePixel(occlusion.X*scale) - int(rect.X)
			top = nativeStagePixel(occlusion.Y*scale) - int(rect.Y)
			width = nativeStagePixel((occlusion.X+occlusion.W)*scale) - nativeStagePixel(occlusion.X*scale)
			height = nativeStagePixel((occlusion.Y+occlusion.H)*scale) - nativeStagePixel(occlusion.Y*scale)
		}
		if width <= 0 || height <= 0 {
			continue
		}
		radius := nativeStagePixel(occlusion.Radius * scale)
		maxRadius := minInt(width, height) / 2
		if radius > maxRadius {
			radius = maxRadius
		}
		out = append(out, cef.OcclusionRect{X: left, Y: top, Width: width, Height: height, Radius: radius})
	}
	return out
}

func nativeStagePixel(value float64) int {
	const maxInt32 = float64(2147483647)
	const minInt32 = float64(-2147483648)
	if math.IsNaN(value) || value <= minInt32 {
		return -2147483648
	}
	if math.IsInf(value, 1) || value >= maxInt32 {
		return 2147483647
	}
	return int(math.Round(value))
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func cloneStageOcclusions(rects []cef.OcclusionRect) []cef.OcclusionRect {
	return append([]cef.OcclusionRect(nil), rects...)
}

func sameStageOcclusions(left, right []cef.OcclusionRect) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
