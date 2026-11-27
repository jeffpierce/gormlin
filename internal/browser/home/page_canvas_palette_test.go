package home

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestPageCanvasMatchesFrontendPalette(t *testing.T) {
	tokens, err := os.ReadFile("../../../frontend/src/tokens/colors.css")
	if err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`--color-surface-base:\s*oklch\(([0-9.]+) ([0-9.]+) ([0-9.]+)\);`)
	match := token.FindSubmatch(tokens)
	if len(match) != 4 {
		t.Fatal("frontend --color-surface-base must be an opaque OKLCH color")
	}
	read := func(part []byte) float64 {
		value, err := strconv.ParseFloat(string(part), 64)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	r, g, b := oklchSRGB(read(match[1]), read(match[2]), read(match[3]))
	want := fmt.Sprintf("0xFF%02X%02X%02Xu", r, g, b)
	header, err := os.ReadFile("../cef/shim_page_canvas.h")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(header), "#define SHIM_PAGE_PALETTE_ARGB "+want) {
		t.Errorf("native page canvas must match --color-surface-base as %s", want)
	}
	home, _, _ := Lookup("gormlin://home/")
	privateHome, _, _ := LookupPrivate("gormlin://home/private/")
	for name, page := range map[string][]byte{"Home": home, "Private Home": privateHome} {
		if !strings.Contains(string(page), string(match[0])) {
			t.Errorf("%s must use the frontend --color-surface-base value", name)
		}
	}
}

// Convert the CSS OKLCH token to the 8-bit sRGB channels used by CefColor.
func oklchSRGB(lightness, chroma, hue float64) (uint8, uint8, uint8) {
	h := hue * math.Pi / 180
	a, b := chroma*math.Cos(h), chroma*math.Sin(h)
	l := math.Pow(lightness+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(lightness-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(lightness-0.0894841775*a-1.2914855480*b, 3)
	channel := func(linear float64) uint8 {
		linear = math.Max(0, math.Min(1, linear))
		if linear <= 0.0031308 {
			return uint8(math.Round(255 * 12.92 * linear))
		}
		return uint8(math.Round(255 * (1.055*math.Pow(linear, 1.0/2.4) - 0.055)))
	}
	return channel(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		channel(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		channel(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s)
}
