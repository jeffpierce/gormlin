//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func inputProbeDPR(t *testing.T, ctx context.Context, host *Host, handle Handle) float64 {
	t.Helper()
	result, err := host.ReadContextEval(ctx, handle, nil, "String(window.devicePixelRatio)")
	if err != nil {
		t.Fatalf("read probe devicePixelRatio: %v", err)
	}
	dpr, err := strconv.ParseFloat(result.Value, 64)
	if err != nil || dpr <= 0 {
		t.Fatalf("invalid probe devicePixelRatio %q: %v", result.Value, err)
	}
	return dpr
}

func logInputProbeScale(t *testing.T, ctx context.Context, host *Host, handle Handle) float64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	zoom, err := host.ObserveZoom(ctx, handle)
	if err != nil {
		t.Fatalf("read probe zoom: %v", err)
	}
	dpr := inputProbeDPR(t, ctx, host, handle)
	scale := dpr / zoom.Factor
	t.Logf("handle=%d device_pixel_ratio=%.5f page_zoom=%.5f device_scale_factor=%.5f", handle, dpr, zoom.Factor, scale)
	return scale
}

func verifyZoomedInput(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	scale := logInputProbeScale(t, ctx, host, handle)
	zoomCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	level := math.Log(1.5) / math.Log(1.2)
	zoom, err := host.ZoomContext(zoomCtx, handle, "restore", &level)
	if err != nil {
		t.Fatalf("set CEF probe zoom: %v", err)
	}
	for {
		dpr := inputProbeDPR(t, zoomCtx, host, handle)
		if math.Abs(dpr-scale*zoom.Factor) < 0.001 {
			t.Logf("handle=%d device_pixel_ratio=%.5f page_zoom=%.5f device_scale_factor=%.5f", handle, dpr, zoom.Factor, dpr/zoom.Factor)
			break
		}
		select {
		case <-zoomCtx.Done():
			t.Fatalf("renderer did not apply page zoom %.5f: dpr=%.5f", zoom.Factor, dpr)
		case <-time.After(20 * time.Millisecond):
		}
	}
	call := diag.WithDispatch(ctx, diag.Dispatch{ID: "zoomed-input-probe", Action: "trusted_input_probe"})
	if err := host.ClickContext(call, handle, 100, 100, 0, 1, 0); err != nil {
		t.Fatalf("click at page zoom %.5f: %v", zoom.Factor, err)
	}
	click := waitProbe(t, host, handle, "click")["click"]
	want := 100 / zoom.Factor
	if !click.Trusted || math.Abs(click.ClientX-want) >= 1 || math.Abs(click.ClientY-want) >= 1 {
		t.Fatalf("zoomed click %+v, want trusted near CSS (%.5f, %.5f)", click, want, want)
	}
	t.Logf("dispatch_id=zoomed-input-probe trusted=%t view_dip=(100,100) client_css=(%g,%g)", click.Trusted, click.ClientX, click.ClientY)
}
