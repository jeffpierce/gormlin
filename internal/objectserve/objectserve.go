// Package objectserve is the one place that turns a gormlin-objects digest into
// an open, validated file for the shells that stream it (the in-app CEF object
// handler and the LAN remote view). It never reads a whole object into memory:
// callers get an *os.File and a validated byte range.
package objectserve

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBytes is the largest object served. It matches the artifact store's
// 128 MiB file cap (internal/tools/artifact MaxFile); ordinary objects stay
// under the 32 MiB objects.MaxSize the store enforces when they are written.
const MaxBytes int64 = 128 << 20

// Error codes for Open. They are logged and mapped to HTTP statuses by callers.
var (
	ErrInvalid  = errors.New("objectserve: invalid object address")
	ErrNotFound = errors.New("objectserve: object not found")
	ErrTooLarge = errors.New("objectserve: object exceeds the serve limit")
	ErrNotFile  = errors.New("objectserve: object is not a regular file")
)

// ValidDigest reports whether s is 64 lowercase hex characters.
func ValidDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// DigestFromParts validates the path segments sha256/aa/bb/<digest> and
// returns the digest. The two directory segments must be the digest's first
// two byte pairs; nothing else is accepted.
func DigestFromParts(parts []string) (string, bool) {
	if len(parts) != 4 || parts[0] != "sha256" || !ValidDigest(parts[3]) ||
		parts[1] != parts[3][:2] || parts[2] != parts[3][2:4] {
		return "", false
	}
	return parts[3], true
}

// Object is one open object file. Close it when the response ends.
type Object struct {
	File   *os.File
	Size   int64
	Digest string
}

// Close releases the file.
func (o *Object) Close() error { return o.File.Close() }

// Open opens <root>/sha256/aa/bb/<digest>. The path is rebuilt from the digest,
// never from caller text, and the file must be a regular, non-symlink file no
// larger than MaxBytes. The size is taken from the open handle so a swap
// between Lstat and Open is caught.
func Open(root, digest string) (*Object, error) {
	if !ValidDigest(digest) || root == "" {
		return nil, ErrInvalid
	}
	path := filepath.Join(root, "sha256", digest[:2], digest[2:4], digest)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("objectserve: stat: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotFile
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("objectserve: open: %w", err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(info, fi) {
		f.Close()
		return nil, ErrNotFile
	}
	if fi.Size() > MaxBytes {
		f.Close()
		return nil, ErrTooLarge
	}
	return &Object{File: f, Size: fi.Size(), Digest: digest}, nil
}

// Prefix returns up to n leading bytes (for content sniffing).
func (o *Object) Prefix(n int) []byte {
	if int64(n) > o.Size {
		n = int(o.Size)
	}
	buf := make([]byte, n)
	got, _ := o.File.ReadAt(buf, 0) // a short read only shortens the sniff window
	return buf[:got]
}

// Range is the byte window to serve. Partial is true for a 206 response.
type Range struct {
	Start, Length int64
	Partial       bool
}

// ContentRange is the Content-Range header value for a partial response.
func (r Range) ContentRange(size int64) string {
	return fmt.Sprintf("bytes %d-%d/%d", r.Start, r.Start+r.Length-1, size)
}

// ParseRange reads one RFC 9110 byte range against an object of size bytes.
// An absent, malformed, non-bytes or multi-range header serves the whole
// object (the spec allows ignoring a Range). A single range that starts at or
// past the end is unsatisfiable: ok is false and the caller answers 416 with
// "Content-Range: bytes */size".
func ParseRange(header string, size int64) (Range, bool) {
	whole := Range{Start: 0, Length: size}
	header = strings.TrimSpace(header)
	if header == "" || !strings.HasPrefix(strings.ToLower(header), "bytes=") {
		return whole, true
	}
	spec := strings.TrimSpace(header[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return whole, true
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return whole, true
	}
	first, last := strings.TrimSpace(spec[:dash]), strings.TrimSpace(spec[dash+1:])
	if first == "" {
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < 0 {
			return whole, true
		}
		if n == 0 || size == 0 {
			return Range{}, false
		}
		if n > size {
			n = size
		}
		return Range{Start: size - n, Length: n, Partial: true}, true
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return whole, true
	}
	end := size - 1
	if last != "" {
		e, err := strconv.ParseInt(last, 10, 64)
		if err != nil || e < start {
			return whole, true
		}
		if e < end {
			end = e
		}
	}
	if start >= size {
		return Range{}, false
	}
	return Range{Start: start, Length: end - start + 1, Partial: true}, true
}

// SVGMIME is the one markup type the shells label. Responses with it carry a
// sandboxing Content-Security-Policy (SVGCSP) so a navigated-to SVG cannot run
// script; inside <img> an SVG never runs script anyway. Slide previews need it.
const (
	SVGMIME = "image/svg+xml"
	SVGCSP  = "sandbox; default-src 'none'; style-src 'unsafe-inline'"
)

// SniffMIME maps leading object bytes to the small set of types the shells
// are willing to label. truncated says prefix is only the start of a larger\n// object. Markup is never labelled as markup; the shell does
// not render it, the artifact viewer fetches it as text.
func SniffMIME(prefix []byte, truncated bool) string {
	const fallback = "application/octet-stream"
	if looksLikeSVG(prefix) {
		return SVGMIME
	}
	if len(prefix) == 0 || looksLikeMarkup(prefix) {
		return fallback
	}
	window := prefix
	if len(window) > 512 {
		window = window[:512]
	}
	detected := strings.ToLower(strings.TrimSpace(strings.SplitN(http.DetectContentType(window), ";", 2)[0]))
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp",
		"audio/mpeg", "audio/ogg", "audio/wav", "audio/wave", "audio/x-wav", "audio/aiff", "audio/x-aiff", "audio/flac", "audio/aac",
		"video/mp4", "video/webm", "video/ogg", "video/mpeg", "video/quicktime",
		"application/pdf":
		return detected
	case "text/plain":
		if safePlainText(prefix, truncated) {
			return "text/plain; charset=utf-8"
		}
	}
	return fallback
}

func looksLikeMarkup(b []byte) bool {
	b = trimBOM(b)
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n' || b[0] == '\f') {
		b = b[1:]
	}
	return len(b) > 0 && b[0] == '<'
}

// looksLikeSVG reports whether the prefix is an SVG document: after a BOM,
// whitespace and any XML declaration, comments or DOCTYPE, the root element is
// <svg. Anything else that starts with "<" stays unlabelled markup.
func looksLikeSVG(b []byte) bool {
	b = trimBOM(b)
	for i := 0; i < 8; i++ {
		b = bytes.TrimLeft(b, " \t\r\n\f")
		switch {
		case bytes.HasPrefix(b, []byte("<?")):
			end := bytes.Index(b, []byte("?>"))
			if end < 0 {
				return false
			}
			b = b[end+2:]
		case bytes.HasPrefix(b, []byte("<!--")):
			end := bytes.Index(b, []byte("-->"))
			if end < 0 {
				return false
			}
			b = b[end+3:]
		case bytes.HasPrefix(b, []byte("<!DOCTYPE")), bytes.HasPrefix(b, []byte("<!doctype")):
			end := bytes.IndexByte(b, '>')
			if end < 0 {
				return false
			}
			b = b[end+1:]
		default:
			return len(b) > 4 && bytes.EqualFold(b[:4], []byte("<svg")) &&
				(b[4] == ' ' || b[4] == '>' || b[4] == '\t' || b[4] == '\r' || b[4] == '\n')
		}
	}
	return false
}

func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf {
		return b[3:]
	}
	return b
}

// safePlainText accepts valid UTF-8 without control bytes. When the prefix is
// only the start of a larger object it may end inside a multi-byte rune, so up
// to three trailing bytes of an incomplete rune are ignored.
func safePlainText(b []byte, truncated bool) bool {
	maxCut := 0
	if truncated {
		maxCut = 3
	}
	for cut := 0; cut <= maxCut && cut <= len(b); cut++ {
		if validUTF8NoControl(b[:len(b)-cut]) {
			return true
		}
	}
	return false
}

func validUTF8NoControl(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' && r != '\f' {
			return false
		}
	}
	return true
}
