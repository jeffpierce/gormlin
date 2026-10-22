package wheel

import (
	"errors"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var systemParametersInfo = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

// Resolve follows CEF's Windows GetUiWheelEventOffset conversion in reverse.
// It reads the current axis setting without changing Windows preferences.
func Resolve(dx, dy int32) (Resolution, error) {
	result := Resolution{Platform: "windows", NativeUnit: "cef_windows_wheel_delta_120"}
	var err error
	result.X, err = resolveWindowsAxis(dx, "x", 0x006C) // SPI_GETWHEELSCROLLCHARS
	if err == nil {
		result.Y, err = resolveWindowsAxis(dy, "y", 0x0068) // SPI_GETWHEELSCROLLLINES
	}
	return result, err
}

func resolveWindowsAxis(pixels int32, axis string, action uintptr) (Axis, error) {
	if pixels == 0 {
		return Axis{}, nil
	}
	var setting uint32
	ok, _, callErr := systemParametersInfo.Call(action, 0, uintptr(unsafe.Pointer(&setting)), 0)
	if ok == 0 {
		return Axis{}, &Error{Code: "ERR-BROWSER-WHEEL-SETTINGS", Axis: axis, Cause: callErr}
	}
	return windowsAxis(pixels, axis, setting)
}

func windowsAxis(pixels int32, axis string, setting uint32) (Axis, error) {
	result := Axis{RequestedContentPixels: pixels, SystemScrollSetting: &setting}
	fail := func(code, message string) (Axis, error) {
		return result, &Error{Code: code, Axis: axis, Cause: errors.New(message)}
	}
	if setting == 0 {
		return fail("ERR-BROWSER-WHEEL-DISABLED", "Windows disables wheel scrolling on this axis")
	}
	if setting == math.MaxUint32 {
		return fail("ERR-BROWSER-WHEEL-PAGE-MODE", "Windows page-at-a-time scrolling has no pixel conversion")
	}
	// CEF uses float32 arithmetic and truncates the resulting pixel offset to
	// an integer. Mirror that arithmetic when disclosing quantization.
	scale := float32(setting) * float32(100.0/3.0)
	magnitude := math.Abs(float64(pixels))
	ideal := magnitude * 120 / float64(scale)
	if ideal > math.MaxInt32 {
		return fail("ERR-BROWSER-WHEEL-OVERFLOW", "pixel request exceeds the native wheel-unit range")
	}
	bestError := math.Inf(1)
	for _, candidate := range []float64{math.Max(1, math.Floor(ideal)), math.Max(1, math.Ceil(ideal))} {
		if candidate > math.MaxInt32 {
			continue
		}
		nominal := math.Trunc(float64((float32(candidate) / 120) * scale))
		if nominal <= 0 || nominal > math.MaxInt32 {
			continue
		}
		if difference := math.Abs(nominal - magnitude); difference < bestError {
			bestError = difference
			result.NativeUnits, result.NominalContentPixels = int32(candidate), int32(nominal)
		}
	}
	if math.IsInf(bestError, 1) {
		return fail("ERR-BROWSER-WHEEL-OVERFLOW", "no nonzero native offset fits the converted pixel range")
	}
	if pixels < 0 {
		result.NativeUnits, result.NominalContentPixels = -result.NativeUnits, -result.NominalContentPixels
	}
	result.QuantizationPixels = int64(result.NominalContentPixels) - int64(pixels)
	return result, nil
}
