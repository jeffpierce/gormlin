package capture

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math/bits"
)

// x11Pixels describes a ZPixmap reply without depending on a running X server.
// The wire's image byte order is independent of the X protocol byte order.
type x11Pixels struct {
	width, height, bpp, pad int
	msb                     bool
	red, green, blue        uint32
}

func (f x11Pixels) encode(data []byte) ([]byte, error) {
	if f.width <= 0 || f.height <= 0 || f.width > 8192 || f.height > 8192 || int64(f.width)*int64(f.height) > maxPixels {
		return nil, fmt.Errorf("invalid X11 image dimensions")
	}
	if (f.bpp != 16 && f.bpp != 24 && f.bpp != 32) || (f.pad != 8 && f.pad != 16 && f.pad != 32) {
		return nil, fmt.Errorf("unsupported X11 image packing")
	}
	masks := []uint32{f.red, f.green, f.blue}
	for _, mask := range masks {
		if mask == 0 || (uint64(mask)>>f.bpp) != 0 {
			return nil, fmt.Errorf("invalid X11 visual mask")
		}
		normalized := mask >> bits.TrailingZeros32(mask)
		if normalized&(normalized+1) != 0 {
			return nil, fmt.Errorf("noncontiguous X11 visual mask")
		}
	}
	if f.red&f.green != 0 || f.red&f.blue != 0 || f.green&f.blue != 0 {
		return nil, fmt.Errorf("overlapping X11 visual masks")
	}
	stride := ((f.width*f.bpp + f.pad - 1) / f.pad) * f.pad / 8
	// X replies add up to three final padding bytes, not another image row.
	needed := stride * f.height
	if len(data) < needed || len(data) > needed+3 {
		return nil, fmt.Errorf("invalid X11 pixel payload length")
	}
	img := image.NewNRGBA(image.Rect(0, 0, f.width, f.height))
	for y := 0; y < f.height; y++ {
		for x := 0; x < f.width; x++ {
			raw := data[y*stride+x*f.bpp/8:][:f.bpp/8]
			var pixel uint32
			for i, b := range raw {
				shift := i * 8
				if f.msb {
					shift = (len(raw) - 1 - i) * 8
				}
				pixel |= uint32(b) << shift
			}
			offset := y*img.Stride + x*4
			for channel, mask := range masks {
				shift := bits.TrailingZeros32(mask)
				max := uint64(mask >> shift)
				img.Pix[offset+channel] = uint8((uint64((pixel&mask)>>shift)*255 + max/2) / max)
			}
			// The captured window may have an ARGB visual. Composite pixmap channels
			// are premultiplied; flattening against black avoids invented alpha/background.
			img.Pix[offset+3] = 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	if out.Len() > maxPNGBytes {
		return nil, fmt.Errorf("X11 PNG exceeds size limit")
	}
	return out.Bytes(), nil
}
