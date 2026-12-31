package imageimport

import (
	"archive/zip"
	"bytes"
	"io"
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
	".docm": "application/vnd.ms-word.document.macroEnabled.12",
	".dotx": "application/vnd.openxmlformats-officedocument.wordprocessingml.template",
	".dotm": "application/vnd.ms-word.template.macroEnabled.12",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xlsm": "application/vnd.ms-excel.sheet.macroEnabled.12",
	".xlsb": "application/vnd.ms-excel.sheet.binary.macroEnabled.12",
	".xltx": "application/vnd.openxmlformats-officedocument.spreadsheetml.template",
	".xltm": "application/vnd.ms-excel.template.macroEnabled.12",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".pptm": "application/vnd.ms-powerpoint.presentation.macroEnabled.12",
	".potx": "application/vnd.openxmlformats-officedocument.presentationml.template",
	".potm": "application/vnd.ms-powerpoint.template.macroEnabled.12",
	".ppsx": "application/vnd.openxmlformats-officedocument.presentationml.slideshow",
	".ppsm": "application/vnd.ms-powerpoint.slideshow.macroEnabled.12",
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
	case ext == ".rtf" || bytes.HasPrefix(data, []byte("{\\rtf")):
		return documentInfo(filename, len(data), "rtf", "application/rtf"), nil
	}
	// Text is decided by the bytes and only named by the extension. Valid UTF-8
	// with no NUL is text; a known binary container is never text, even when its
	// first bytes happen to decode as UTF-8.
	if !binaryContainer(detected) && utf8.Valid(data) && !containsNUL(data) {
		mediaType := textTypes[ext]
		if mediaType == "" {
			mediaType = "text/plain"
		}
		return documentInfo(filename, len(data), "utf8_text", mediaType), nil
	}
	// Sound and video: the name pins the codec, because one container magic
	// (EBML, RIFF, ISO base media) covers several types; a signature names a
	// file whose own name says nothing.
	if mediaType, ok := namedTypes[ext]; ok && isMediaType(mediaType) {
		return documentInfo(filename, len(data), "media_name:"+ext, mediaType), nil
	}
	if isMediaType(detected) {
		return documentInfo(filename, len(data), "media_bytes", detected), nil
	}
	if mediaType, ok := namedTypes[ext]; ok {
		return documentInfo(filename, len(data), "name:"+ext, mediaType), nil
	}
	// An unnamed OOXML or OpenDocument package keeps its own type.
	if isZIP(data) {
		if mediaType := zipPackageType(data); mediaType != "" {
			return documentInfo(filename, len(data), "zip_manifest", mediaType), nil
		}
		return documentInfo(filename, len(data), "zip_bytes", "application/zip"), nil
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

// zipPackageType reads an unnamed package's own manifest so a renamed .docx or
// .odt keeps its real type instead of becoming a plain archive. Only the two
// manifest entries are opened, each bounded, so nothing is extracted to disk.
func zipPackageType(data []byte) string {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	for _, f := range r.File {
		if f.Name != "mimetype" {
			continue
		}
		b, ok := readZipEntry(f, 128)
		if !ok {
			continue
		}
		v := string(b)
		switch {
		case strings.Contains(v, "opendocument.spreadsheet"):
			return namedTypes[".ods"]
		case strings.Contains(v, "opendocument.presentation"):
			return namedTypes[".odp"]
		case strings.Contains(v, "opendocument.graphics"):
			return namedTypes[".odg"]
		case strings.Contains(v, "opendocument.text"):
			return namedTypes[".odt"]
		}
	}
	for _, f := range r.File {
		if f.Name != "[Content_Types].xml" {
			continue
		}
		b, ok := readZipEntry(f, 1<<20)
		if !ok {
			continue
		}
		v := strings.ToLower(string(b))
		// The main part wins over an embedded chart workbook's default entry.
		switch {
		case strings.Contains(v, "/word/document.xml") && strings.Contains(v, "macroenabled"):
			return namedTypes[".docm"]
		case strings.Contains(v, "/word/document.xml"):
			return namedTypes[".docx"]
		case strings.Contains(v, "/ppt/presentation.xml") && strings.Contains(v, "macroenabled"):
			return namedTypes[".pptm"]
		case strings.Contains(v, "/ppt/presentation.xml"):
			return namedTypes[".pptx"]
		case strings.Contains(v, "/xl/workbook.xml") && strings.Contains(v, "macroenabled"):
			return namedTypes[".xlsm"]
		case strings.Contains(v, "/xl/workbook.xml"):
			return namedTypes[".xlsx"]
		}
	}
	return ""
}

func readZipEntry(f *zip.File, limit int64) ([]byte, bool) {
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, limit))
	if err != nil {
		return nil, false
	}
	return b, true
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
