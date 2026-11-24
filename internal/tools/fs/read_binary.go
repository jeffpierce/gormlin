package fs

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const binaryReadSniffBytes = 8 << 10

type binaryExtension struct {
	kind string
}

var binaryExtensions = map[string]binaryExtension{
	".pdf": {kind: "PDF"}, ".docx": {kind: "DOCX document"}, ".xlsx": {kind: "XLSX spreadsheet"}, ".pptx": {kind: "PPTX presentation"},
	".doc": {kind: "Word document"}, ".xls": {kind: "Excel spreadsheet"}, ".ppt": {kind: "PowerPoint presentation"},
	".odt": {kind: "OpenDocument text"}, ".ods": {kind: "OpenDocument spreadsheet"}, ".odp": {kind: "OpenDocument presentation"},
	".png": {kind: "PNG image"}, ".jpg": {kind: "JPEG image"}, ".jpeg": {kind: "JPEG image"},
	".gif": {kind: "GIF image"}, ".webp": {kind: "WebP image"}, ".bmp": {kind: "BMP image"},
	".tif": {kind: "TIFF image"}, ".tiff": {kind: "TIFF image"}, ".ico": {kind: "icon image"},
	".avif": {kind: "AVIF image"}, ".heic": {kind: "HEIC image"}, ".heif": {kind: "HEIF image"},
	".zip": {kind: "ZIP archive"}, ".rar": {kind: "RAR archive"}, ".7z": {kind: "7-Zip archive"}, ".tar": {kind: "TAR archive"},
	".gz": {kind: "gzip archive"}, ".bz2": {kind: "bzip2 archive"}, ".xz": {kind: "XZ archive"}, ".zst": {kind: "Zstandard archive"},
	".exe": {kind: "Windows executable"}, ".dll": {kind: "Windows executable"}, ".sys": {kind: "Windows executable"},
	".elf": {kind: "ELF executable"}, ".so": {kind: "shared library"}, ".dylib": {kind: "macOS executable"}, ".app": {kind: "application bundle"},
	".wasm": {kind: "WebAssembly binary"}, ".class": {kind: "Java class file"}, ".bin": {kind: "binary file"},
	".mp3": {kind: "audio file"}, ".wav": {kind: "audio file"}, ".ogg": {kind: "audio file"}, ".flac": {kind: "audio file"},
	".mp4": {kind: "video file"}, ".mov": {kind: "video file"}, ".avi": {kind: "video file"}, ".mkv": {kind: "video file"},
}

func detectBinary(path string, data []byte) (kind, cause string, binary bool) {
	if kind, ok := binaryMagic(data, strings.ToLower(filepath.Ext(path))); ok {
		return kind, "recognized_magic_number", true
	}
	if info, ok := binaryExtensions[strings.ToLower(filepath.Ext(path))]; ok {
		return info.kind, "known_binary_extension", true
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "binary file", "nul_byte", true
	}
	sniff := data[:min(len(data), binaryReadSniffBytes)]
	// Invalid UTF-8 alone is not binary: Windows-1252/Latin-1 text (old CSVs,
	// legacy tool output) is common. Only call it binary when control bytes
	// dominate; legacy 8-bit text is read with invalid sequences replaced.
	if !utf8.Valid(sniff) && controlByteRatio(sniff) > 0.10 {
		return "binary file", "control_bytes_dominate", true
	}
	return "", "", false
}

// controlByteRatio is the share of bytes below 0x20 other than tab, newline,
// carriage return, form feed, backspace and ESC (ANSI color in logs).
func controlByteRatio(sniff []byte) float64 {
	if len(sniff) == 0 {
		return 0
	}
	control := 0
	for _, b := range sniff {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' && b != '\f' && b != '\b' && b != 0x1b {
			control++
		}
	}
	return float64(control) / float64(len(sniff))
}

// decodeUTF16Text decodes a UTF-16 file that starts with a byte-order mark
// into UTF-8. Without a BOM nothing is guessed.
func decodeUTF16Text(data []byte) ([]byte, string, bool) {
	if len(data) < 2 || len(data)%2 != 0 {
		return nil, "", false
	}
	var order func([]byte) uint16
	encoding := ""
	switch {
	case data[0] == 0xFF && data[1] == 0xFE:
		order, encoding = func(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }, "utf-16le"
	case data[0] == 0xFE && data[1] == 0xFF:
		order, encoding = func(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }, "utf-16be"
	default:
		return nil, "", false
	}
	units := make([]uint16, 0, len(data)/2-1)
	for i := 2; i+1 < len(data); i += 2 {
		units = append(units, order(data[i:i+2]))
	}
	return []byte(string(utf16.Decode(units))), encoding, true
}

func binaryMagic(data []byte, extension string) (string, bool) {
	switch {
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return "PDF", true
	case len(data) >= 4 && (bytes.Equal(data[:4], []byte("PK\x03\x04")) || bytes.Equal(data[:4], []byte("PK\x05\x06")) || bytes.Equal(data[:4], []byte("PK\x07\x08"))):
		if info, ok := binaryExtensions[extension]; ok &&
			(strings.Contains(info.kind, "document") || strings.Contains(info.kind, "spreadsheet") || strings.Contains(info.kind, "presentation") || strings.Contains(info.kind, "OpenDocument")) {
			return info.kind, true
		}
		return "ZIP archive", true
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG image", true
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "JPEG image", true
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "GIF image", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "WebP image", true
	case bytes.HasPrefix(data, []byte("BM")):
		return "BMP image", true
	case len(data) >= 4 && (bytes.Equal(data[:4], []byte("II*\x00")) || bytes.Equal(data[:4], []byte("MM\x00*"))):
		return "TIFF image", true
	case bytes.HasPrefix(data, []byte("Rar!\x1a\x07")):
		return "RAR archive", true
	case bytes.HasPrefix(data, []byte("7z\xbc\xaf\x27\x1c")):
		return "7-Zip archive", true
	case bytes.HasPrefix(data, []byte("\x1f\x8b")):
		return "gzip archive", true
	case bytes.HasPrefix(data, []byte("BZh")):
		return "bzip2 archive", true
	case bytes.HasPrefix(data, []byte("\xfd7zXZ\x00")):
		return "XZ archive", true
	case bytes.HasPrefix(data, []byte("\x28\xb5\x2f\xfd")):
		return "Zstandard archive", true
	case len(data) >= 265 && string(data[257:262]) == "ustar":
		return "TAR archive", true
	case bytes.HasPrefix(data, []byte("!<arch>\n")):
		return "archive", true
	case bytes.HasPrefix(data, []byte("\x7fELF")):
		return "ELF executable", true
	case bytes.HasPrefix(data, []byte("MZ")):
		return "Windows executable", true
	case bytes.HasPrefix(data, []byte("\xfe\xed\xfa\xce")) || bytes.HasPrefix(data, []byte("\xce\xfa\xed\xfe")) ||
		bytes.HasPrefix(data, []byte("\xfe\xed\xfa\xcf")) || bytes.HasPrefix(data, []byte("\xcf\xfa\xed\xfe")):
		return "Mach-O executable", true
	case len(data) >= 4 && (bytes.Equal(data[:4], []byte("\x00asm"))):
		return "WebAssembly binary", true
	case len(data) >= 4 && bytes.Equal(data[:4], []byte("\xca\xfe\xba\xbe")):
		return "Java class file or Mach-O binary", true
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		if info, ok := binaryExtensions[extension]; ok {
			return info.kind, true
		}
		return "media container", true
	}
	return "", false
}

func binaryReadRefusal(path, kind string, size int64) string {
	sizeText := fmt.Sprintf("%d bytes", size)
	if size >= 1<<20 {
		sizeText = fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	} else if size >= 1<<10 {
		sizeText = fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	}
	if strings.Contains(kind, "image") {
		return fmt.Sprintf("This is a %s (%s). fs read shows PNG, JPEG, GIF and WebP images; convert this one to PNG with exec (for example ImageMagick or ffmpeg) and read the copy. The original is at %q.", kind, sizeText, path)
	}
	if kind == "PDF" {
		return fmt.Sprintf("This is a PDF (%s). fs read returns text only. Use exec with pdftotext to convert it, or attach it to the conversation if this model accepts files.", sizeText)
	}
	if strings.Contains(kind, "audio") || strings.Contains(kind, "video") || strings.Contains(kind, "media") {
		return fmt.Sprintf("This is a %s (%s). fs read returns text only. Use exec with a media tool such as ffmpeg to inspect or convert it, or attach it if this model accepts files.", kind, sizeText)
	}
	if strings.Contains(kind, "archive") {
		return fmt.Sprintf("This is a %s (%s). fs read returns text only. Use exec with an archive tool such as unzip or 7z to inspect or extract it, or attach it if this model accepts files.", kind, sizeText)
	}
	if strings.Contains(kind, "executable") || strings.Contains(kind, "library") || strings.Contains(kind, "binary") || strings.Contains(kind, "class file") {
		return fmt.Sprintf("This is a %s (%s). fs read returns text only. Use a format-aware binary inspection tool through exec; attach it to the conversation if this model accepts files.", kind, sizeText)
	}
	return fmt.Sprintf("This is a %s (%s). fs read returns text only. Use an appropriate converter (for example exec with LibreOffice or another document tool), or attach it to the conversation if this model accepts files.", kind, sizeText)
}
