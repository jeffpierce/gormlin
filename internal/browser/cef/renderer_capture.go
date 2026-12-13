//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"runtime"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
)

// CaptureRenderer asks this exact live CEF browser for a freshly rendered
// viewport. A hidden stage view remains a valid target. The private compositor
// request never shows/activates a view or injects human input. Before/after
// native lifetime/geometry reads reject a replaced target; pixels are an
// instantaneous observation, not an atomic DOM/document snapshot.
func (h *Host) CaptureRenderer(ctx context.Context, handle Handle) (capture.Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	started := time.Now().UTC()
	before, err := h.rendererCaptureTarget(ctx, handle)
	if err != nil {
		return capture.Result{}, fmt.Errorf("browser capture: target before: %w", err)
	}
	raw, requestID, err := h.observedRendererRead(ctx, handle, "viewport_screenshot")
	if err != nil {
		return capture.Result{}, fmt.Errorf("browser capture: compositor: %w", err)
	}
	after, err := h.rendererCaptureTarget(ctx, handle)
	if err != nil {
		return capture.Result{}, fmt.Errorf("browser capture: target after: %w", err)
	}
	if after != before {
		return capture.Result{}, fmt.Errorf("browser capture: target lifetime or geometry changed")
	}
	result, err := decodeRendererPNG(raw)
	if err != nil {
		return capture.Result{}, err
	}
	unit := "screen_physical_pixels"
	if runtime.GOOS == "darwin" {
		unit = "cef_views_parent_DIP"
	} else if runtime.GOOS == "linux" {
		unit = "x11_parent_physical_pixels"
	}
	result.Metadata = capture.Metadata{
		Source: "cef-renderer-viewport", OwnerPID: uint32(os.Getpid()),
		BrowserID: int64(before.browserID), RendererRequestID: requestID,
		RendererViewHandle: before.view, RendererTargetBounds: &before.bounds, RendererTargetBoundsUnit: unit,
		StartedAt: started, CompletedAt: time.Now().UTC(),
		TimestampBasis: "host_request_interval; no_native_frame_timestamp",
		PixelFormat:    "PNG", ColorLimitation: "renderer_encoded; HDR_fidelity_unqualified",
		HostAnnotationsIncluded: false, OSCursorExcluded: true,
		Consistency: "same_native_browser_lifetime_and_geometry_before_after; DOM_and_pixels_not_atomic",
	}
	h.log.Info("cef.capture.observed", "module", moduleBrowser, "receipt", true,
		"request_id", requestID, "handle", handle, "browser_id", before.browserID,
		"view", before.view, "native_child", before.nativeChild,
		"geometry_revision", before.geometryRevision,
		"target_bounds", before.bounds, "source", result.Metadata.Source,
		"width", result.Width, "height", result.Height, "png_bytes", len(result.PNG),
		"elapsed_ms", time.Since(started).Milliseconds())
	return result, nil
}

type rendererCaptureTarget struct {
	browserID        int
	view             uint64
	nativeChild      uint64
	geometryRevision uint64
	bounds           capture.Bounds
}

func (h *Host) rendererCaptureTarget(ctx context.Context, handle Handle) (rendererCaptureTarget, error) {
	var target rendererCaptureTarget
	err := h.DoContext(ctx, func() error {
		var native C.shim_capture_target_t
		if C.shim_capture_target(C.int(handle), &native) == 0 {
			return fmt.Errorf("native browser target unavailable")
		}
		target = rendererCaptureTarget{browserID: int(native.browser_id), view: uint64(native.view),
			nativeChild: uint64(native.native_child), geometryRevision: uint64(native.geometry_revision),
			bounds: capture.Bounds{X: int(native.x), Y: int(native.y), Width: int(native.width), Height: int(native.height)}}
		return nil
	})
	return target, err
}

func decodeRendererPNG(raw []byte) (capture.Result, error) {
	var reply struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || reply.Data == "" {
		return capture.Result{}, fmt.Errorf("browser capture: invalid compositor result")
	}
	if base64.StdEncoding.DecodedLen(len(reply.Data)) > 32*1024*1024 {
		return capture.Result{}, fmt.Errorf("browser capture: PNG exceeds byte limit")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(reply.Data)
	if err != nil {
		return capture.Result{}, fmt.Errorf("browser capture: invalid PNG encoding")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 ||
		int64(config.Width)*int64(config.Height) > 16*1024*1024 {
		return capture.Result{}, fmt.Errorf("browser capture: invalid PNG dimensions")
	}
	return capture.Result{PNG: data, Width: config.Width, Height: config.Height}, nil
}
