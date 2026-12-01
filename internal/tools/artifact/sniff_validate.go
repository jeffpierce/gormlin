package artifact

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func pathText(data []byte) (string, bool) {
	if len(data) >= 2 && (bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff})) {
		if (len(data)-2)%2 != 0 {
			data = data[:len(data)-1]
		}
		words := make([]uint16, 0, (len(data)-2)/2)
		for i := 2; i+1 < len(data); i += 2 {
			if data[0] == 0xff {
				words = append(words, binary.LittleEndian.Uint16(data[i:i+2]))
			} else {
				words = append(words, binary.BigEndian.Uint16(data[i:i+2]))
			}
		}
		text := string(utf16.Decode(words))
		return text, !strings.ContainsRune(text, '\x00')
	}
	if !utf8.Valid(data) || bytes.Contains(data, []byte{0}) {
		return "", false
	}
	return strings.TrimPrefix(string(data), "\ufeff"), true
}

func validatedBinary(data []byte, size int64) bool {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")):
		return true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return true
	case validGIF(data), validBMP(data), validPDFHeader(data), validRTF(data), validMP3(data), validOgg(data), validFLAC(data):
		return true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && (string(data[8:12]) == "WEBP" || string(data[8:12]) == "WAVE"):
		return true
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		return true
	case len(data) >= 4 && (bytes.Equal(data[:4], []byte("II*\x00")) || bytes.Equal(data[:4], []byte("MM\x00*"))):
		return true
	case len(data) >= 8 && bytes.Equal(data[:8], []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")):
		return true
	case bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")):
		return true
	}
	return false
}

func validGIF(b []byte) bool {
	if len(b) < 13 || (string(b[:6]) != "GIF87a" && string(b[:6]) != "GIF89a") ||
		binary.LittleEndian.Uint16(b[6:8]) == 0 || binary.LittleEndian.Uint16(b[8:10]) == 0 {
		return false
	}
	// The logical screen descriptor's packed byte determines whether a global
	// color table follows and its exact size. A signature plus arbitrary text
	// often has plausible dimensions but cannot contain this required table.
	packed := b[10]
	tableBytes := 0
	if packed&0x80 != 0 {
		tableBytes = 3 * (2 << (packed & 7))
	}
	block := 13 + tableBytes
	return len(b) > block && (b[block] == 0x21 || b[block] == 0x2c || b[block] == 0x3b)
}

func validBMP(b []byte) bool {
	if len(b) < 26 || string(b[:2]) != "BM" || binary.LittleEndian.Uint16(b[6:8]) != 0 || binary.LittleEndian.Uint16(b[8:10]) != 0 {
		return false
	}
	fileSize, offset := binary.LittleEndian.Uint32(b[2:6]), binary.LittleEndian.Uint32(b[10:14])
	dib := binary.LittleEndian.Uint32(b[14:18])
	if fileSize < 26 || offset < 26 || offset > fileSize || (dib != 12 && dib < 40) {
		return false
	}
	if dib == 12 {
		return len(b) >= 26 && binary.LittleEndian.Uint16(b[22:24]) == 1
	}
	return len(b) >= 28 && binary.LittleEndian.Uint16(b[26:28]) == 1
}

func validPDFHeader(b []byte) bool {
	return bytes.HasPrefix(b, []byte("%PDF-1.")) && bytes.Contains(b, []byte("%%EOF"))
}

func validRTF(b []byte) bool {
	s := string(b)
	if !strings.HasPrefix(s, "{\\rtf") || len(s) < 7 || s[5] < '0' || s[5] > '9' {
		return false
	}
	return len(s) == 6 || s[6] == ' ' || s[6] == '\\' || s[6] == '{' || s[6] == '}' || s[6] == '\n' || s[6] == '\r'
}

func validMP3(b []byte) bool {
	if len(b) >= 10 && string(b[:3]) == "ID3" && b[3] >= 2 && b[3] <= 4 && b[4] == 0 {
		for _, v := range b[6:10] {
			if v&0x80 != 0 {
				return false
			}
		}
		size := int(b[6])<<21 | int(b[7])<<14 | int(b[8])<<7 | int(b[9])
		return validMP3Frame(b, 10+size)
	}
	return validMP3Frame(b, 0)
}

func validMP3Frame(b []byte, at int) bool {
	if at+4 > len(b) || b[at] != 0xff || b[at+1]&0xe0 != 0xe0 {
		return false
	}
	version, layer, bitrate, rate := (b[at+1]>>3)&3, (b[at+1]>>1)&3, (b[at+2]>>4)&15, (b[at+2]>>2)&3
	return version != 1 && layer != 0 && bitrate != 0 && bitrate != 15 && rate != 3
}

func validOgg(b []byte) bool {
	return len(b) >= 27 && string(b[:4]) == "OggS" && b[4] == 0 && len(b) >= 27+int(b[26])
}

func validFLAC(b []byte) bool {
	return len(b) >= 42 && string(b[:4]) == "fLaC" && b[4]&0x7f == 0 &&
		b[5] == 0 && b[6] == 0 && b[7] == 34
}
