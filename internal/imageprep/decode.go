package imageprep

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math/bits"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/heic"
)

// DecodeAny decodes with the registered formats, then the cases they miss:
// ISO containers branded mif1/msf1 (most phone HEIC files register under no
// format) and the BMP variants golang.org/x/image/bmp leaves out (16-bit and
// bit-field BMPs, which Windows itself writes).
func DecodeAny(data []byte) (image.Image, string, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err == nil {
		return img, format, nil
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		if img, heicErr := heic.Decode(bytes.NewReader(data)); heicErr == nil {
			return img, "heic", nil
		}
		if img, avifErr := avif.Decode(bytes.NewReader(data)); avifErr == nil {
			return img, "avif", nil
		}
	}
	if bytes.HasPrefix(data, []byte("BM")) {
		if img, bmpErr := decodeBitfieldBMP(data); bmpErr == nil {
			return img, "bmp", nil
		}
	}
	return nil, "", err
}

// decodeBitfieldBMP reads uncompressed 16-, 24- and 32-bit BMPs, with the
// default masks or BI_BITFIELDS masks.
func decodeBitfieldBMP(data []byte) (image.Image, error) {
	if len(data) < 54 {
		return nil, errors.New("bmp: short header")
	}
	le := binary.LittleEndian
	pixels := int(le.Uint32(data[10:]))
	header := int(le.Uint32(data[14:]))
	width, height := int(int32(le.Uint32(data[18:]))), int(int32(le.Uint32(data[22:])))
	bpp, compression := int(le.Uint16(data[28:])), le.Uint32(data[30:])
	topDown := height < 0
	if topDown {
		height = -height
	}
	if width <= 0 || height <= 0 || width > 1<<15 || height > 1<<15 || (bpp != 16 && bpp != 24 && bpp != 32) {
		return nil, errors.New("bmp: unsupported layout")
	}
	var masks [4]uint32
	switch {
	case compression == 3 || compression == 6:
		at := 54
		if header >= 52 {
			at = 14 + 40 // masks live in the V4/V5 header right after the 40-byte part
		}
		count := 3
		if compression == 6 || header >= 56 {
			count = 4
		}
		if at+4*count > len(data) {
			return nil, errors.New("bmp: masks missing")
		}
		for i := 0; i < count; i++ {
			masks[i] = le.Uint32(data[at+4*i:])
		}
	case compression == 0 && bpp == 16:
		masks = [4]uint32{0x7c00, 0x03e0, 0x001f, 0}
	case compression == 0:
		masks = [4]uint32{0xff0000, 0xff00, 0xff, 0}
	default:
		return nil, errors.New("bmp: compressed BMP")
	}
	stride := (width*bpp + 31) / 32 * 4
	if pixels < 0 || pixels+stride*height > len(data) {
		return nil, errors.New("bmp: truncated pixels")
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		row := y
		if !topDown {
			row = height - 1 - y
		}
		line := data[pixels+row*stride:]
		for x := 0; x < width; x++ {
			var v uint32
			switch bpp {
			case 16:
				v = uint32(le.Uint16(line[2*x:]))
			case 24:
				v = uint32(line[3*x]) | uint32(line[3*x+1])<<8 | uint32(line[3*x+2])<<16
			case 32:
				v = le.Uint32(line[4*x:])
			}
			a := uint8(255)
			if masks[3] != 0 {
				a = channel(v, masks[3])
			}
			out.SetNRGBA(x, y, color.NRGBA{R: channel(v, masks[0]), G: channel(v, masks[1]), B: channel(v, masks[2]), A: a})
		}
	}
	return out, nil
}

// channel scales a masked field to 8 bits.
func channel(v, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask)
	field := (v & mask) >> shift
	max := uint32(1)<<width - 1
	return uint8(field * 255 / max)
}
