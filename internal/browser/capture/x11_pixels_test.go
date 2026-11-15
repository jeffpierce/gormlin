package capture

import (
	"bytes"
	"image/png"
	"testing"
)

func TestX11PixelsPacking(t *testing.T) {
	tests := []struct {
		name    string
		format  x11Pixels
		data    []byte
		r, g, b uint32
	}{
		{"little32", x11Pixels{width: 1, height: 1, bpp: 32, pad: 32, red: 0xff0000, green: 0xff00, blue: 0xff}, []byte{0x33, 0x22, 0x11, 0}, 0x1111, 0x2222, 0x3333},
		{"big32", x11Pixels{width: 1, height: 1, bpp: 32, pad: 32, msb: true, red: 0xff0000, green: 0xff00, blue: 0xff}, []byte{0, 0x11, 0x22, 0x33}, 0x1111, 0x2222, 0x3333},
		{"padded24", x11Pixels{width: 1, height: 1, bpp: 24, pad: 32, red: 0xff0000, green: 0xff00, blue: 0xff}, []byte{0x33, 0x22, 0x11, 99}, 0x1111, 0x2222, 0x3333},
		{"rgb565", x11Pixels{width: 1, height: 1, bpp: 16, pad: 16, red: 0xf800, green: 0x7e0, blue: 0x1f}, []byte{0, 0xf8}, 0xffff, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := tt.format.encode(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			r, g, b, a := img.At(0, 0).RGBA()
			if r != tt.r || g != tt.g || b != tt.b || a != 0xffff {
				t.Fatalf("got %x %x %x %x", r, g, b, a)
			}
		})
	}
}

func TestX11PixelsRejectMalformed(t *testing.T) {
	base := x11Pixels{width: 1, height: 1, bpp: 32, pad: 32, red: 0xff0000, green: 0xff00, blue: 0xff}
	for _, mutate := range []func(*x11Pixels){
		func(f *x11Pixels) { f.width = 0 }, func(f *x11Pixels) { f.width = 8193 },
		func(f *x11Pixels) { f.bpp = 8 }, func(f *x11Pixels) { f.pad = 0 },
		func(f *x11Pixels) { f.red = 0 }, func(f *x11Pixels) { f.green = f.red },
		func(f *x11Pixels) { f.red = 0xa00000 },
	} {
		f := base
		mutate(&f)
		if _, err := f.encode(make([]byte, 4)); err == nil {
			t.Fatal("accepted invalid format")
		}
	}
	for _, size := range []int{0, 3, 8} {
		if _, err := base.encode(make([]byte, size)); err == nil {
			t.Fatalf("accepted size %d", size)
		}
	}
}
