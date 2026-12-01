package artifact

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type detected struct{ family, mediaType, extension, language string }

var extensions = map[string]detected{
	".png": {"image", "image/png", ".png", ""}, ".jpg": {"image", "image/jpeg", ".jpg", ""}, ".jpeg": {"image", "image/jpeg", ".jpg", ""},
	".gif": {"image", "image/gif", ".gif", ""}, ".webp": {"image", "image/webp", ".webp", ""}, ".bmp": {"image", "image/bmp", ".bmp", ""},
	".avif": {"image", "image/avif", ".avif", ""}, ".tif": {"image", "image/tiff", ".tif", ""}, ".tiff": {"image", "image/tiff", ".tif", ""},
	".pdf": {"pdf", "application/pdf", ".pdf", ""},
	".csv": {"spreadsheet", "text/csv", ".csv", ""}, ".tsv": {"spreadsheet", "text/tab-separated-values", ".tsv", ""},
	".xlsx": {"spreadsheet", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx", ""}, ".xlsm": {"spreadsheet", "application/vnd.ms-excel.sheet.macroEnabled.12", ".xlsm", ""},
	".xls": {"spreadsheet", "application/vnd.ms-excel", ".xls", ""}, ".ods": {"spreadsheet", "application/vnd.oasis.opendocument.spreadsheet", ".ods", ""},
	".docx": {"document", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx", ""}, ".docm": {"document", "application/vnd.ms-word.document.macroEnabled.12", ".docm", ""}, ".odt": {"document", "application/vnd.oasis.opendocument.text", ".odt", ""},
	".rtf": {"document", "application/rtf", ".rtf", ""}, ".doc": {"document", "application/msword", ".doc", ""},
	".pptx": {"presentation", "application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx", ""}, ".pptm": {"presentation", "application/vnd.ms-powerpoint.presentation.macroEnabled.12", ".pptm", ""}, ".odp": {"presentation", "application/vnd.oasis.opendocument.presentation", ".odp", ""},
	".ppt": {"presentation", "application/vnd.ms-powerpoint", ".ppt", ""},
	".mp3": {"audio", "audio/mpeg", ".mp3", ""}, ".wav": {"audio", "audio/wav", ".wav", ""}, ".ogg": {"audio", "audio/ogg", ".ogg", ""},
	".flac": {"audio", "audio/flac", ".flac", ""}, ".m4a": {"audio", "audio/mp4", ".m4a", ""},
	".mp4": {"video", "video/mp4", ".mp4", ""}, ".webm": {"video", "video/webm", ".webm", ""}, ".mov": {"video", "video/quicktime", ".mov", ""},
	".zip": {"archive", "application/zip", ".zip", ""}, ".7z": {"archive", "application/x-7z-compressed", ".7z", ""},
	".tar": {"archive", "application/x-tar", ".tar", ""}, ".gz": {"archive", "application/gzip", ".gz", ""},
	".md": {"markdown", "text/markdown", ".md", ""}, ".markdown": {"markdown", "text/markdown", ".md", ""}, ".mmd": {"mermaid", "text/plain", ".mmd", ""},
	".go": {"code", "text/x-go", ".go", "go"}, ".ts": {"code", "text/typescript", ".ts", "typescript"}, ".tsx": {"code", "text/typescript", ".tsx", "typescript"},
	".js": {"code", "text/javascript", ".js", "javascript"}, ".jsx": {"code", "text/javascript", ".jsx", "javascript"}, ".py": {"code", "text/x-python", ".py", "python"},
	".rs": {"code", "text/x-rust", ".rs", "rust"}, ".java": {"code", "text/x-java", ".java", "java"}, ".c": {"code", "text/x-c", ".c", "c"}, ".cpp": {"code", "text/x-c++", ".cpp", "cpp"},
	".json": {"code", "application/json", ".json", "json"}, ".yaml": {"code", "application/yaml", ".yaml", "yaml"}, ".yml": {"code", "application/yaml", ".yml", "yaml"},
	".xml": {"code", "application/xml", ".xml", "xml"}, ".html": {"html", "text/html", ".html", ""}, ".htm": {"html", "text/html", ".html", ""}, ".svg": {"svg", "image/svg+xml", ".svg", ""},
}
var familyExt = map[string]string{"image": ".bin", "spreadsheet": ".csv", "pdf": ".pdf", "document": ".docx", "presentation": ".pptx", "audio": ".mp3", "video": ".mp4", "archive": ".zip", "svg": ".svg", "html": ".html", "markdown": ".md", "mermaid": ".mmd", "code": ".txt", "text": ".txt", "file": ".bin"}

func sniff(data []byte, name, familyHint, kindHint, languageHint string) (detected, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	byExt, known := extensions[ext]
	d := detected{"file", "application/octet-stream", ".bin", ""}
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		d = extensions[".png"]
	} else if bytes.HasPrefix(data, []byte("\xff\xd8\xff")) {
		d = extensions[".jpg"]
	} else if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
		d = extensions[".gif"]
	} else if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		d = extensions[".webp"]
	} else if bytes.HasPrefix(data, []byte("BM")) {
		d = extensions[".bmp"]
	} else if len(data) >= 4 && (bytes.Equal(data[:4], []byte("II*\x00")) || bytes.Equal(data[:4], []byte("MM\x00*"))) {
		d = extensions[".tif"]
	} else if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		brand := string(data[8:min(len(data), 16)])
		if strings.Contains(brand, "M4A ") {
			d = extensions[".m4a"]
		} else if strings.Contains(brand, "avif") || strings.Contains(brand, "avis") {
			d = extensions[".avif"]
		} else if strings.Contains(brand, "qt  ") {
			d = extensions[".mov"]
		} else {
			d = extensions[".mp4"]
		}
	} else if bytes.HasPrefix(data, []byte("%PDF-")) {
		d = extensions[".pdf"]
	} else if bytes.HasPrefix(data, []byte("MZ")) {
		d = detected{"file", "application/octet-stream", ".bin", ""}
	} else if bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) && known && (ext == ".doc" || ext == ".xls" || ext == ".ppt") {
		d = byExt
	} else if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		d = extensions[".wav"]
	} else if bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")) {
		d = extensions[".webm"]
	} else if bytes.HasPrefix(data, []byte("fLaC")) {
		d = extensions[".flac"]
	} else if bytes.HasPrefix(data, []byte("OggS")) {
		d = extensions[".ogg"]
	} else if bytes.HasPrefix(data, []byte("ID3")) || len(data) > 1 && data[0] == 0xff && data[1]&0xe0 == 0xe0 {
		d = extensions[".mp3"]
	} else if bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")) || bytes.HasPrefix(data, []byte("PK\x07\x08")) {
		d = zipFamily(data, byExt, known)
	} else if bytes.HasPrefix(data, []byte("7z\xbc\xaf\x27\x1c")) {
		d = extensions[".7z"]
	} else if bytes.HasPrefix(data, []byte("\x1f\x8b")) {
		d = extensions[".gz"]
	} else if len(data) > 262 && string(data[257:262]) == "ustar" {
		d = extensions[".tar"]
	} else if bytes.HasPrefix(data, []byte("{\\rtf")) {
		d = extensions[".rtf"]
	} else if len(data) > 0 && utf8.Valid(data) && !bytes.Contains(data, []byte{0}) {
		if legacyTextKind(kindHint) {
			d = legacyDetected(kindHint)
		} else {
			d = keepTextExtension(sniffText(data, name, byExt, known, familyHint, kindHint, languageHint), name)
		}
	}
	overridden := false
	hint := familyHint
	if hint == "" {
		hint = kindHint
	}
	if hint != "" && hint != d.family {
		overridden = true
	}
	if languageHint != "" && d.family != "code" {
		overridden = true
	}
	if known && d.family != byExt.family {
		overridden = true
	}
	if !known && d.family == "file" && ext != "" {
		d.extension = ext
	}
	return d, overridden
}

// sniffContent trusts the content input contract: the caller has already
// validated UTF-8, so binary-looking prefixes are ordinary text here.
func sniffContent(data []byte, name, familyHint, kindHint, languageHint string) (detected, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	byExt, known := extensions[ext]
	d := keepTextExtension(sniffText(data, name, byExt, known, familyHint, kindHint, languageHint), name)
	if legacyTextKind(kindHint) {
		d = legacyDetected(kindHint)
	}
	overridden := familyHint != "" && familyHint != d.family || kindHint != "" && kindHint != d.family ||
		languageHint != "" && d.family != "code" || known && byExt.family != d.family
	if !known && d.family == "text" && ext != "" {
		d.extension = ext
	}
	return d, overridden
}

func legacyTextKind(kind string) bool {
	return kind == "html" || kind == "svg" || kind == "markdown" || kind == "mermaid"
}
func legacyDetected(kind string) detected {
	switch kind {
	case "html":
		return extensions[".html"]
	case "svg":
		return extensions[".svg"]
	case "markdown":
		return extensions[".md"]
	default:
		return extensions[".mmd"]
	}
}
func zipFamily(data []byte, _ detected, _ bool) detected {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return extensions[".zip"]
	}
	return classifyZip(r)
}

func sniffPath(f *os.File, size int64, name, familyHint, kindHint, languageHint string) (detected, bool, error) {
	if size < 0 || size > MaxFile {
		return detected{}, false, fmt.Errorf("source exceeds artifact size cap")
	}
	header := make([]byte, 8<<10)
	n, readErr := f.ReadAt(header, 0)
	if readErr != nil && readErr != io.EOF {
		return detected{}, false, readErr
	}
	header = header[:n]
	text, textOK := pathText(header)
	utf16BOM := bytes.HasPrefix(header, []byte{0xff, 0xfe}) || bytes.HasPrefix(header, []byte{0xfe, 0xff})
	isBinary := validatedBinary(header, size) && !(utf16BOM && textOK)
	if bytes.HasPrefix(header, []byte("%PDF-")) && size > int64(len(header)) {
		tail := make([]byte, min(size, 1024))
		if n, tailErr := f.ReadAt(tail, size-int64(len(tail))); tailErr == nil || tailErr == io.EOF {
			isBinary = bytes.Contains(tail[:n], []byte("%%EOF"))
		}
	}
	if textOK && !isBinary {
		ext := strings.ToLower(filepath.Ext(name))
		byExt, known := extensions[ext]
		d := keepTextExtension(sniffText([]byte(text), name, byExt, known, familyHint, kindHint, languageHint), name)
		return d, (familyHint != "" && familyHint != d.family) || (kindHint != "" && kindHint != d.family) ||
			(languageHint != "" && d.family != "code") || (known && byExt.family != d.family), nil
	}
	header = trimIncompleteUTF8Suffix(header)
	if bytes.HasPrefix(header, []byte("PK\x03\x04")) || bytes.HasPrefix(header, []byte("PK\x05\x06")) || bytes.HasPrefix(header, []byte("PK\x07\x08")) {
		zr, zerr := zip.NewReader(f, size)
		if zerr != nil {
			return extensions[".zip"], familyHint != "" && familyHint != "archive", nil
		}
		d := classifyZip(zr)
		return d, (familyHint != "" && familyHint != d.family) || (kindHint != "" && kindHint != d.family), nil
	}
	d, over := sniff(header, name, familyHint, kindHint, languageHint)
	return d, over, nil
}

func trimIncompleteUTF8Suffix(data []byte) []byte {
	if len(data) == 0 || utf8.Valid(data) {
		return data
	}
	i := len(data) - 1
	for i > 0 && data[i]&0xc0 == 0x80 {
		i--
	}
	lead := data[i]
	want := 0
	switch {
	case lead&0xe0 == 0xc0:
		want = 2
	case lead&0xf0 == 0xe0:
		want = 3
	case lead&0xf8 == 0xf0:
		want = 4
	}
	if want > len(data)-i {
		return data[:i]
	}
	return data
}

func classifyZip(r *zip.Reader) detected {
	for _, f := range r.File {
		if f.Name != "mimetype" {
			continue
		}
		rc, e := f.Open()
		if e != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 128))
		_ = rc.Close()
		v := string(b)
		if strings.Contains(v, "opendocument.spreadsheet") {
			return extensions[".ods"]
		}
		if strings.Contains(v, "opendocument.text") {
			return extensions[".odt"]
		}
		if strings.Contains(v, "opendocument.presentation") {
			return extensions[".odp"]
		}
	}
	for _, f := range r.File {
		if f.Name != "[Content_Types].xml" {
			continue
		}
		rc, e := f.Open()
		if e != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		_ = rc.Close()
		v := strings.ToLower(string(b))
		// Main part wins over embedded chart workbook defaults.
		switch {
		case strings.Contains(v, `/word/document.xml`) && strings.Contains(v, "macroenabled"):
			return detected{"document", "application/vnd.ms-word.document.macroEnabled.12", ".docm", ""}
		case strings.Contains(v, `/word/document.xml`):
			return extensions[".docx"]
		case strings.Contains(v, `/ppt/presentation.xml`) && strings.Contains(v, "macroenabled"):
			return detected{"presentation", "application/vnd.ms-powerpoint.presentation.macroEnabled.12", ".pptm", ""}
		case strings.Contains(v, `/ppt/presentation.xml`):
			return extensions[".pptx"]
		case strings.Contains(v, `/xl/workbook.xml`) && strings.Contains(v, "macroenabled"):
			return extensions[".xlsm"]
		case strings.Contains(v, `/xl/workbook.xml`):
			return extensions[".xlsx"]
		}
	}
	return extensions[".zip"]
}
func extensionFor(d detected) string {
	if d.extension != "" {
		return d.extension
	}
	return familyExt[d.family]
}
