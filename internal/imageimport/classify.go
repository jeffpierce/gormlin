package imageimport

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// textTypes maps a filename extension to the media type recorded for a UTF-8
// text attachment. Any other extension is plain text: the content decides
// whether a file is text, the extension only names the type.
var textTypes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown", ".json": "application/json",
	".csv": "text/csv", ".tsv": "text/tab-separated-values", ".iif": "text/tab-separated-values",
	".html": "text/html", ".htm": "text/html",
	".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
	".toml": "application/toml", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".cjs": "text/javascript", ".jsx": "text/javascript",
	".ts": "text/typescript", ".tsx": "text/typescript", ".go": "text/x-go", ".rs": "text/x-rust",
	".py": "text/x-python", ".sh": "text/x-shellscript", ".bash": "text/x-shellscript",
	".zsh": "text/x-shellscript", ".ps1": "text/x-powershell", ".sql": "application/sql",
	".java": "text/x-java", ".c": "text/x-c", ".h": "text/x-c", ".cpp": "text/x-c++",
	".hpp": "text/x-c++", ".cs": "text/x-csharp", ".rb": "text/x-ruby", ".php": "text/x-php",
	".txt": "text/plain", ".text": "text/plain", ".log": "text/plain", ".ini": "text/plain",
	".cfg": "text/plain", ".conf": "text/plain", ".properties": "text/plain",
}

// namedTypes are the types the file's own name decides. Container formats (a
// ZIP package, an OLE compound file) share one signature whatever they hold, so
// a .docx named file stays a Word document rather than becoming an archive; a
// known extension therefore takes precedence over the ZIP signature. Audio and
// video names pin the exact codec type when sniffing cannot. Every value is the
// registered, parameter-free, lower-case media type, never an OS mapping.
var namedTypes = map[string]string{
	// New Office: OOXML packages.
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".docm": "application/vnd.ms-word.document.macroenabled.12",
	".dotx": "application/vnd.openxmlformats-officedocument.wordprocessingml.template",
	".dotm": "application/vnd.ms-word.template.macroenabled.12",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xlsm": "application/vnd.ms-excel.sheet.macroenabled.12",
	".xlsb": "application/vnd.ms-excel.sheet.binary.macroenabled.12",
	".xltx": "application/vnd.openxmlformats-officedocument.spreadsheetml.template",
	".xltm": "application/vnd.ms-excel.template.macroenabled.12",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".pptm": "application/vnd.ms-powerpoint.presentation.macroenabled.12",
	".potx": "application/vnd.openxmlformats-officedocument.presentationml.template",
	".potm": "application/vnd.ms-powerpoint.template.macroenabled.12",
	".ppsx": "application/vnd.openxmlformats-officedocument.presentationml.slideshow",
	".ppsm": "application/vnd.ms-powerpoint.slideshow.macroenabled.12",
	// Old Office: OLE compound files.
	".doc": "application/msword", ".dot": "application/msword", ".wiz": "application/msword",
	".xls": "application/vnd.ms-excel", ".xlt": "application/vnd.ms-excel",
	".xla": "application/vnd.ms-excel", ".xlb": "application/vnd.ms-excel",
	".xlc": "application/vnd.ms-excel", ".xlm": "application/vnd.ms-excel",
	".xlw": "application/vnd.ms-excel",
	".ppt": "application/vnd.ms-powerpoint", ".pot": "application/vnd.ms-powerpoint",
	".pps": "application/vnd.ms-powerpoint", ".ppa": "application/vnd.ms-powerpoint",
	".pwz": "application/vnd.ms-powerpoint",
	// OpenDocument, Apple iWork, EPUB.
	".odt":   "application/vnd.oasis.opendocument.text",
	".ods":   "application/vnd.oasis.opendocument.spreadsheet",
	".odp":   "application/vnd.oasis.opendocument.presentation",
	".odg":   "application/vnd.oasis.opendocument.graphics",
	".pages": "application/vnd.apple.pages", ".numbers": "application/vnd.apple.numbers",
	".key": "application/vnd.apple.keynote", ".epub": "application/epub+zip",
	// Archives.
	".zip": "application/zip", ".7z": "application/x-7z-compressed",
	".rar": "application/vnd.rar", ".tar": "application/x-tar",
	".gz": "application/gzip", ".tgz": "application/gzip",
	".bz2": "application/x-bzip2", ".xz": "application/x-xz",
	// Audio.
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".flac": "audio/flac",
	".aif": "audio/aiff", ".aiff": "audio/aiff", ".wma": "audio/x-ms-wma", ".amr": "audio/amr",
	// Video.
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
	".mov": "video/quicktime", ".avi": "video/x-msvideo", ".flv": "video/x-flv",
	".webm": "video/webm", ".wmv": "video/x-ms-wmv", ".3gp": "video/3gpp",
	".mkv": "video/x-matroska", ".ts": "video/mp2t",
}

// classify decides what an uploaded file is: an image, audio or video, a PDF, a
// text file, an Office/OpenDocument/iWork package, or an archive. Bytes that
// match none of those are stored as application/octet-stream and delivered to
// the provider by local file path; binary bytes are never turned into chat text.
func classify(filename string, data []byte) (imageInfo, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	detected := canonicalMediaType(http.DetectContentType(data))
	switch {
	// An image is an image whatever it is named, and is prepared as today.
	case strings.HasPrefix(detected, "image/") || isPhoneImage(data) || isTIFF(data):
		info, err := inspect(data)
		if err != nil {
			return imageInfo{}, err
		}
		classifyCause(filename, len(data), "image_bytes", info.mediaType)
		return info, nil
	// A PDF is a PDF whatever it is named.
	case detected == "application/pdf":
		return documentInfo(filename, len(data), "pdf_bytes", "application/pdf"), nil
	// RTF is ASCII but a document, not plain text.
	case bytes.HasPrefix(data, []byte("{\\rtf")):
		return documentInfo(filename, len(data), "rtf", "application/rtf"), nil
	}
	// ZIP packages use a shared signature; only package extensions refine it.
	// Never parse a central directory during classification.
	if isZIP(data) {
		if mediaType, ok := namedTypes[ext]; ok && zipNamedType(mediaType) {
			return documentInfo(filename, len(data), "zip_name:"+ext, mediaType), nil
		}
		return documentInfo(filename, len(data), "zip_bytes", "application/zip"), nil
	}
	// Short media signatures (notably ID3) also begin ordinary prose.
	// Check text before accepting those signatures, even with a media suffix.
	if !binaryContainer(detected) && utf8.Valid(data) && !containsNUL(data) {
		mediaType := textTypes[ext]
		if mediaType == "" {
			mediaType = "text/plain"
		}
		return documentInfo(filename, len(data), "utf8_text", mediaType), nil
	}
	// A name can refine a recognized container, but cannot turn unrelated bytes
	// into a provider-native document or media file.
	if mediaType, ok := namedTypes[ext]; ok && nameMatchesBytes(ext, mediaType, detected, data) {
		return documentInfo(filename, len(data), "matched_name:"+ext, mediaType), nil
	}
	if isMediaType(detected) {
		return documentInfo(filename, len(data), "media_bytes", detected), nil
	}
	// An archive signature names the type when the name does not.
	if mediaType, ok := sniffedContainers[detected]; ok {
		return documentInfo(filename, len(data), "archive_bytes", mediaType), nil
	}
	return documentInfo(filename, len(data), "unknown_binary", "application/octet-stream"), nil
}

// sniffedContainers: archive signatures content sniffing reports as a type of
// their own. ZIP is handled separately, because a ZIP may be an Office package.
var sniffedContainers = map[string]string{
	"application/gzip":             "application/gzip",
	"application/x-gzip":           "application/gzip",
	"application/x-rar-compressed": "application/vnd.rar",
}

func documentInfo(filename string, size int, rule, mediaType string) imageInfo {
	classifyCause(filename, size, rule, mediaType)
	return imageInfo{kind: seam.ContentBlockDocument, mediaType: mediaType}
}

// classifyCause records which rule matched, so an unexpected media type is
// diagnosable from the log instead of by reading this file. The import worker
// logs the outcome (ready or refused) with the type it stored.
func classifyCause(filename string, size int, rule, mediaType string) {
	slog.Default().Debug("attachment classified", "module", "imageimport",
		"filename", logName(filename), "rule", rule, "media_type", mediaType, "bytes", size)
}

// isMediaType: sound and video are the provider's audio and video inputs.
func isMediaType(mediaType string) bool {
	return strings.HasPrefix(mediaType, "audio/") || strings.HasPrefix(mediaType, "video/")
}

// canonicalMediaType makes a sniffed type comparable: no parameters, lower
// case, and the registered name for the few sniffing spellings that differ.
func canonicalMediaType(raw string) string {
	if i := strings.IndexByte(raw, ';'); i >= 0 {
		raw = raw[:i]
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "audio/wave", "audio/x-wav":
		return "audio/wav"
	case "application/ogg":
		return "audio/ogg"
	case "video/avi":
		return "video/x-msvideo"
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// binaryContainer: a type whose signature is a container, so bytes that decode
// as UTF-8 are still not text.
func binaryContainer(detected string) bool {
	if strings.HasPrefix(detected, "font/") {
		return true
	}
	switch detected {
	case "application/zip", "application/gzip", "application/x-gzip", "application/x-compress",
		"application/x-7z-compressed", "application/x-rar-compressed", "application/wasm",
		"application/vnd.ms-fontobject":
		return true
	}
	return false
}

func isZIP(data []byte) bool {
	return bytes.HasPrefix(data, []byte("PK\x03\x04")) ||
		bytes.HasPrefix(data, []byte("PK\x05\x06")) ||
		bytes.HasPrefix(data, []byte("PK\x07\x08"))
}

// zipNamedType restricts name-based refinement to ZIP-based packages.
func zipNamedType(mediaType string) bool {
	return mediaType == "application/zip" || mediaType == "application/epub+zip" ||
		strings.HasPrefix(mediaType, "application/vnd.openxmlformats-officedocument.") ||
		strings.HasPrefix(mediaType, "application/vnd.oasis.opendocument.") ||
		strings.HasPrefix(mediaType, "application/vnd.apple.") ||
		strings.Contains(mediaType, "macroenabled")
}

func nameMatchesBytes(ext, mediaType, detected string, data []byte) bool {
	if mediaType == "application/vnd.ms-excel" && len(data) >= 8 {
		id, size := binary.LittleEndian.Uint16(data), binary.LittleEndian.Uint16(data[2:])
		if (id == 0x0009 && size == 4 || (id == 0x0209 || id == 0x0409) && size == 6 || id == 0x0809 && (size == 8 || size == 16)) && int(size)+4 <= len(data) {
			return true
		}
	}
	if bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) {
		return mediaType == "application/msword" || mediaType == "application/vnd.ms-excel" || mediaType == "application/vnd.ms-powerpoint"
	}
	if mediaType == detected && detected != "application/octet-stream" {
		return true
	}
	// Families with shared container signatures need their filename to refine
	// the subtype. These checks do not claim other binary formats as media.
	switch {
	case bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12:
		return (string(data[8:12]) == "WAVE" && mediaType == "audio/wav") ||
			(string(data[8:12]) == "AVI " && mediaType == "video/x-msvideo")
	case ext == ".mov" && len(data) >= 8 && (string(data[4:8]) == "moov" || string(data[4:8]) == "mdat") && (binary.BigEndian.Uint32(data[:4]) == 0 || binary.BigEndian.Uint32(data[:4]) >= 8):
		return true
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		return ext == ".mp4" || ext == ".m4v" || ext == ".m4a" || ext == ".mov" || ext == ".3gp"
	case bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")):
		return ext == ".webm" || ext == ".mkv"
	case bytes.HasPrefix(data, []byte("\x30\x26\xb2\x75\x8e\x66\xcf\x11\xa6\xd9\x00\xaa\x00\x62\xce\x6c")):
		return ext == ".wmv" || ext == ".wma"
	case bytes.HasPrefix(data, []byte("ID3")):
		return ext == ".mp3"
	case bytes.HasPrefix(data, []byte("fLaC")):
		return ext == ".flac"
	case len(data) >= 12 && string(data[:4]) == "FORM" && (string(data[8:12]) == "AIFF" || string(data[8:12]) == "AIFC"):
		return ext == ".aif" || ext == ".aiff"
	case len(data) >= 2 && data[0] == 0xff && data[1]&0xf6 == 0xf0:
		return ext == ".aac"
	case len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1]&0x06 != 0:
		return ext == ".mp3"
	case bytes.HasPrefix(data, []byte("\x00\x00\x01\xba")), bytes.HasPrefix(data, []byte("\x00\x00\x01\xb3")):
		return mediaType == "video/mpeg"
	case bytes.HasPrefix(data, []byte("FLV\x01")):
		return ext == ".flv"
	}
	return false
}

// isTIFF: content sniffing calls TIFF application/octet-stream.
func isTIFF(data []byte) bool {
	return len(data) >= 4 && (string(data[:4]) == "II*\x00" || string(data[:4]) == "MM\x00*")
}

func containsNUL(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}
