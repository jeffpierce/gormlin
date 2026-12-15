//go:build linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

func nativeAXTarget(ctx context.Context, h *Host, handle Handle) (platformAXTarget, error) {
	var target platformAXTarget
	err := h.DoContext(ctx, func() error {
		var native C.shim_capture_target_t
		if C.shim_capture_target(C.int(handle), &native) == 0 {
			return fmt.Errorf("CEF X11 browser target unavailable")
		}
		shell := uint64(C.shim_views_window_handle())
		if shell == 0 || native.native_child == 0 {
			return fmt.Errorf("CEF X11 shell or browser window unavailable")
		}
		target = platformAXTarget{windowID: strconv.FormatUint(shell, 10), childX: int(native.x),
			childY: int(native.y), width: int(native.width), height: int(native.height)}
		return nil
	})
	return target, err
}

func nativeAXSource() string { return "linux_atspi" }

func selectPlatformAX(response computeruse.Response, target platformAXTarget) ([]computeruse.Element, error) {
	if response.Window == nil {
		return nil, fmt.Errorf("AT-SPI response omitted the matched X11 window")
	}
	wanted := computeruse.Rect{X: response.Window.Bounds.X + target.childX,
		Y: response.Window.Bounds.Y + target.childY, Width: target.width, Height: target.height}
	best, bestScore := -1, 0.80
	for i, element := range response.Elements {
		role := strings.ToLower(element.Role)
		if !strings.Contains(role, "web") && !strings.Contains(role, "document") {
			continue
		}
		score := boundsOverlap(wanted, element.Bounds)
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, fmt.Errorf("AT-SPI exposed no web/document node covering the CEF browser bounds %v", wanted)
	}
	root := response.Elements[best].ID
	children := make(map[string][]string, len(response.Elements))
	byID := make(map[string]computeruse.Element, len(response.Elements))
	for _, element := range response.Elements {
		byID[element.ID] = element
		if element.ParentID != "" {
			children[element.ParentID] = append(children[element.ParentID], element.ID)
		}
	}
	selected := make([]computeruse.Element, 0, 128)
	queue := []string{root}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		element, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("AT-SPI subtree lost element %q", id)
		}
		if id == root {
			element.ParentID = ""
		}
		selected = append(selected, element)
		queue = append(queue, children[id]...)
	}
	return selected, nil
}

func boundsOverlap(a, b computeruse.Rect) float64 {
	if a.Width <= 0 || a.Height <= 0 || b.Width <= 0 || b.Height <= 0 {
		return 0
	}
	x1, y1 := max(a.X, b.X), max(a.Y, b.Y)
	x2, y2 := min(a.X+a.Width, b.X+b.Width), min(a.Y+a.Height, b.Y+b.Height)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	intersection := float64((x2 - x1) * (y2 - y1))
	union := float64(a.Width*a.Height+b.Width*b.Height) - intersection
	if union <= 0 {
		return 0
	}
	return intersection / union
}
