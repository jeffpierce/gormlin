// Package wheel resolves pixel requests into the platform units consumed by CEF.
// Raw CEF wheel APIs retain their existing platform-specific units.
package wheel

import (
	"fmt"
	"log/slog"
)

type Axis struct {
	RequestedContentPixels int32   `json:"requested_content_pixels"`
	NativeUnits            int32   `json:"native_units"`
	NominalContentPixels   int32   `json:"nominal_content_pixels"`
	QuantizationPixels     int64   `json:"quantization_pixels"`
	SystemScrollSetting    *uint32 `json:"system_scroll_setting,omitempty"`
}

// Resolution describes conversion before native issuance, not page movement.
// Content-motion signs are opposite the requested document scroll direction.
type Resolution struct {
	Platform   string `json:"platform"`
	NativeUnit string `json:"native_unit"`
	X          Axis   `json:"x"`
	Y          Axis   `json:"y"`
}

func (a Axis) LogValue() slog.Value {
	values := []slog.Attr{
		slog.Int("requested_content_pixels", int(a.RequestedContentPixels)),
		slog.Int("native_units", int(a.NativeUnits)),
		slog.Int("nominal_content_pixels", int(a.NominalContentPixels)),
		slog.Int64("quantization_pixels", a.QuantizationPixels),
	}
	if a.SystemScrollSetting != nil {
		values = append(values, slog.Uint64("system_scroll_setting", uint64(*a.SystemScrollSetting)))
	}
	return slog.GroupValue(values...)
}

func (r Resolution) LogValue() slog.Value {
	return slog.GroupValue(slog.String("platform", r.Platform), slog.String("native_unit", r.NativeUnit),
		slog.Any("x", r.X), slog.Any("y", r.Y))
}

type Error struct {
	Code  string
	Axis  string
	Cause error
}

func (e *Error) Error() string {
	return fmt.Sprintf("native wheel conversion failed (%s, axis=%s): %v", e.Code, e.Axis, e.Cause)
}

func (e *Error) Unwrap() error { return e.Cause }

func direct(dx, dy int32, platform string) Resolution {
	return Resolution{
		Platform: platform, NativeUnit: "cef_precise_pixel_content_offset",
		X: Axis{RequestedContentPixels: dx, NativeUnits: dx, NominalContentPixels: dx},
		Y: Axis{RequestedContentPixels: dy, NativeUnits: dy, NominalContentPixels: dy},
	}
}
