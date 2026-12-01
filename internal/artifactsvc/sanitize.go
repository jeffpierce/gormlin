package artifactsvc

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxFileNameBytes = 120
	maxExtBytes      = 16
)

// reservedDeviceNames are the Windows device names; a name whose stem (the text
// before the first dot) matches one is reserved with or without an extension.
var reservedDeviceNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SanitizeFileName turns an artifact's recorded filename into one safe path
// element for the file written under artifact-open. It never returns a path:
// directory parts are dropped, and the result is never empty ("artifact" plus
// a safe extension is used when nothing usable remains).
//
// It removes: path separators and everything before them, "." and "..", NUL and
// other control characters, bidirectional overrides and isolates (U+202A-202E,
// U+2066-2069, marks), zero-width and other format characters, and the Windows
// invalid set <>:"|?*; it strips trailing dots and spaces; it prefixes "_" to
// reserved device names (CON, NUL, COM1, ... with or without an extension); and
// it caps the length while keeping a short extension.
func SanitizeFileName(name string) string {
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "_")
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
			continue // dropped outright: bidi overrides, zero-width, controls
		case strings.ContainsRune(`<>:"|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	name = strings.TrimLeft(b.String(), " ")
	name = strings.TrimRight(name, ". ")
	if name == "" || strings.Trim(name, ".") == "" {
		return "artifact"
	}
	stem := name
	if dot := strings.IndexByte(name, '.'); dot >= 0 {
		stem = name[:dot]
	}
	if reservedDeviceNames[strings.ToUpper(strings.TrimRight(stem, " "))] || reservedSuperscript(stem) {
		name = "_" + name
	}
	return capFileName(name)
}

// reservedSuperscript catches COM¹, COM², COM³ and LPT¹-³, which Windows also
// treats as devices.
func reservedSuperscript(stem string) bool {
	up := strings.ToUpper(strings.TrimRight(stem, " "))
	if len(up) < 4 || (!strings.HasPrefix(up, "COM") && !strings.HasPrefix(up, "LPT")) {
		return false
	}
	switch strings.TrimPrefix(strings.TrimPrefix(up, "COM"), "LPT") {
	case "¹", "²", "³":
		return true
	}
	return false
}

func capFileName(name string) string {
	if len(name) <= maxFileNameBytes {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > maxExtBytes || len(ext) == len(name) {
		ext = ""
	}
	stem := name[:len(name)-len(ext)]
	limit := maxFileNameBytes - len(ext)
	for len(stem) > limit || !utf8.ValidString(stem) {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	stem = strings.TrimRight(stem, ". ")
	if stem == "" {
		stem = "artifact"
	}
	return stem + ext
}

// openAllowedExtensions are the only file types Open in app will hand to the OS
// default handler: OOXML/ODF documents, raster pictures, sound and video and
// plain data. Markup that renders (.svg .html .htm .xml) is excluded because the
// default browser would show it from file:// with no CSP, and .doc .xls .ppt .rtf
// are excluded because app-written files carry no mark-of-the-web. Those can
// still be previewed in the viewer, revealed or downloaded. It is an allowlist
// because the agent chooses the file name for a "file" artifact, and the set of
// Windows/macOS/Linux types that run or install code (.exe .rdp .msc .iso .jnlp
// .xbap .wsc .appinstaller .library-ms .diagcab .slk .iqy .xlam .theme .ocx .vhd
// .cab and many more) cannot be listed completely. Anything else, including a
// name with no extension or a doubled one like report.pdf.exe, can still be
// revealed, downloaded and previewed as bytes, but is never launched.
var openAllowedExtensions = map[string]bool{
	".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".tif": true, ".tiff": true, ".ico": true, ".avif": true,
	".txt": true, ".md": true, ".markdown": true, ".csv": true, ".tsv": true, ".json": true, ".yaml": true, ".yml": true, ".log": true,
	".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true,
	".mp3": true, ".wav": true, ".ogg": true, ".oga": true, ".flac": true, ".m4a": true, ".aac": true, ".opus": true,
	".mp4": true, ".webm": true, ".mov": true, ".mkv": true, ".avi": true, ".m4v": true,
	".zip": true,
}

// OpenBlocked reports whether the sanitized name's extension is outside the
// launch allowlist, and the extension it judged ("" when there is none).
func OpenBlocked(sanitized string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(sanitized))
	return ext, !openAllowedExtensions[ext]
}
