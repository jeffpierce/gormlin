package imageprep

import (
	"bytes"
	"encoding/binary"
)

// largestIconEntry returns the biggest image inside a Windows .ico: an
// embedded PNG as is, or a DIB with a BMP file header put in front of it.
func largestIconEntry(data []byte) ([]byte, bool) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[0:]) != 0 || binary.LittleEndian.Uint16(data[2:]) != 1 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:]))
	best, bestArea := []byte(nil), -1
	for i := 0; i < count; i++ {
		entry := 6 + 16*i
		if entry+16 > len(data) {
			return nil, false
		}
		w, h := int(data[entry]), int(data[entry+1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(data[entry+8:]))
		offset := int(binary.LittleEndian.Uint32(data[entry+12:]))
		if offset < 0 || size <= 0 || offset+size > len(data) || w*h <= bestArea {
			continue
		}
		best, bestArea = data[offset:offset+size], w*h
	}
	if best == nil {
		return nil, false
	}
	if bytes.HasPrefix(best, []byte("\x89PNG")) {
		return best, true
	}
	return dibAsBMP(best)
}

// dibAsBMP turns an icon's DIB (whose height counts the AND mask too) into a BMP file.
func dibAsBMP(dib []byte) ([]byte, bool) {
	if len(dib) < 40 {
		return nil, false
	}
	header := int(binary.LittleEndian.Uint32(dib[0:]))
	bits := int(binary.LittleEndian.Uint16(dib[14:]))
	colors := int(binary.LittleEndian.Uint32(dib[32:]))
	if colors == 0 && bits <= 8 {
		colors = 1 << bits
	}
	fixed := append([]byte(nil), dib...)
	height := int32(binary.LittleEndian.Uint32(fixed[8:]))
	binary.LittleEndian.PutUint32(fixed[8:], uint32(height/2))
	out := make([]byte, 14, 14+len(fixed))
	out[0], out[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(out[2:], uint32(14+len(fixed)))
	binary.LittleEndian.PutUint32(out[10:], uint32(14+header+4*colors))
	return append(out, fixed...), true
}
