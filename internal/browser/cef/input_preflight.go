//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"log/slog"
)

// InputPreflight is the native presentation state of one content handle, read
// on the CEF UI thread. Darwin fills the AppKit fields; Windows and Linux
// report them "n/a" and rely on browser_visible/browser_enabled, which their
// owner readback already measures. Flag values: "true", "false", "missing"
// (no such view/window), "n/a", or "unavailable" (no readback at all).
type InputPreflight struct {
	Readback               string
	OwnerActive            bool
	BrowserVisible         bool
	BrowserEnabled         bool
	ContainerHidden        string
	PageHidden             string
	WindowVisible          string
	WindowMiniaturized     string
	WindowOcclusionVisible string
	EverShown              string
	Bounds                 [4]int
}

// readInputPreflight must run on the CEF UI thread (Darwin: AppKit main).
func readInputPreflight(handle Handle) InputPreflight {
	var r C.shim_owner_readback_t
	if C.shim_owner_readback(C.int(handle), &r) == 0 {
		return InputPreflight{Readback: "unavailable", ContainerHidden: "unavailable", PageHidden: "unavailable",
			WindowVisible: "unavailable", WindowMiniaturized: "unavailable",
			WindowOcclusionVisible: "unavailable", EverShown: "unavailable"}
	}
	p := InputPreflight{Readback: "ok", OwnerActive: r.active != 0,
		BrowserVisible: r.browser_visible != 0, BrowserEnabled: r.browser_enabled != 0,
		Bounds: [4]int{int(r.x), int(r.y), int(r.width), int(r.height)}}
	if r.preflight == 0 {
		p.ContainerHidden, p.PageHidden, p.WindowVisible = "n/a", "n/a", "n/a"
		p.WindowMiniaturized, p.WindowOcclusionVisible, p.EverShown = "n/a", "n/a", "n/a"
		return p
	}
	p.ContainerHidden = preflightFlag(r.container_hidden)
	p.PageHidden = preflightFlag(r.page_hidden)
	p.WindowVisible = preflightFlag(r.window_visible)
	p.WindowMiniaturized = preflightFlag(r.window_miniaturized)
	p.WindowOcclusionVisible = preflightFlag(r.window_occlusion_visible)
	p.EverShown = preflightFlag(r.ever_shown)
	return p
}

func preflightFlag(value C.int) string {
	switch {
	case value < 0:
		return "missing"
	case value == 0:
		return "false"
	default:
		return "true"
	}
}

// LogValue renders the readback as one "preflight" group. Every member is a
// string or bool so the boot-time scan reads it back from JSON or text.
func (p InputPreflight) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("readback", p.Readback),
		slog.Bool("owner_active", p.OwnerActive),
		slog.Bool("browser_visible", p.BrowserVisible),
		slog.Bool("browser_enabled", p.BrowserEnabled),
		slog.String("container_hidden", p.ContainerHidden),
		slog.String("page_hidden_or_ancestor", p.PageHidden),
		slog.String("window_visible", p.WindowVisible),
		slog.String("window_miniaturized", p.WindowMiniaturized),
		slog.String("window_occlusion_visible", p.WindowOcclusionVisible),
		slog.String("ever_shown", p.EverShown),
		slog.Any("bounds", p.Bounds[:]),
	)
}

// SurfacePreflightContext reads the same native state outside an input unit,
// for presentation receipts. It never changes visibility or focus.
func (h *Host) SurfacePreflightContext(ctx context.Context, handle Handle) (InputPreflight, error) {
	var p InputPreflight
	err := h.DoContext(ctx, func() error {
		p = readInputPreflight(handle)
		return nil
	})
	if err != nil {
		return InputPreflight{}, err
	}
	return p, nil
}

var _ slog.LogValuer = InputPreflight{}
