package wheel

import (
	"errors"
	"math"
	"testing"
)

func TestWitnessedWindowsPixelConversion(t *testing.T) {
	for _, requested := range []int32{600, -600} {
		axis, err := windowsAxis(requested, "y", 3)
		if err != nil {
			t.Fatal(err)
		}
		if axis.NativeUnits != requested*6/5 || axis.NominalContentPixels != requested || axis.QuantizationPixels != 0 {
			t.Fatalf("600-pixel operator regression: %+v", axis)
		}
	}
	axis, err := windowsAxis(600, "x", 1)
	if err != nil || axis.NativeUnits != 2160 || axis.NominalContentPixels != 600 {
		t.Fatalf("axis-specific Windows setting: %+v, %v", axis, err)
	}
}

func TestWindowsWheelConversionLimits(t *testing.T) {
	for _, tc := range []struct {
		setting uint32
		pixels  int32
		code    string
	}{
		{0, 600, "ERR-BROWSER-WHEEL-DISABLED"},
		{math.MaxUint32, 600, "ERR-BROWSER-WHEEL-PAGE-MODE"},
		{3, math.MaxInt32, "ERR-BROWSER-WHEEL-OVERFLOW"},
	} {
		_, err := windowsAxis(tc.pixels, "y", tc.setting)
		var typed *Error
		if !errors.As(err, &typed) || typed.Code != tc.code {
			t.Fatalf("setting %d, pixels %d: %v", tc.setting, tc.pixels, err)
		}
	}
	axis, err := windowsAxis(1, "y", 30)
	if err != nil || axis.NativeUnits == 0 || axis.QuantizationPixels != int64(axis.NominalContentPixels)-1 {
		t.Fatalf("unavoidable native quantization must be disclosed: %+v, %v", axis, err)
	}
}
