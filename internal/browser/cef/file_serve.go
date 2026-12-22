//go:build windows || darwin || linux

package cef

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/objectserve"
)

// serveGatedFile answers a gated page's request for a local file from the
// file the gate opened and checked. Chromium never opens the path itself, so
// a name swapped after the check changes nothing. held is false when no gate
// holds the page: Chromium then loads the file as it always does.
func serveGatedFile(browserID int, page filePage, rawURL, rangeHeader string) (out externalOpen, held bool) {
	gate, run, owner := page.gate()
	var file *localfile.Opened
	var err error
	if gate != nil {
		file, err = gate(rawURL, true)
	}
	if file == nil && err == nil {
		// It may have been allowed while a gate still held.
		fileScopes.loading(browserID, "")
		return externalOpen{}, false
	}
	fileScopes.loading(browserID, run)
	if err == nil {
		out, err = openedFileResponse(file, rawURL, rangeHeader)
	}
	if err != nil {
		out = refusal(404, "")
		out.body = []byte("This file could not be opened.")
		out.length = int64(len(out.body))
	}
	if h := getActiveHost(); h != nil {
		cause := ""
		if errors.Is(err, fs.ErrNotExist) {
			cause = "not_found"
		} else if err != nil {
			cause = "refused_or_unreadable"
		}
		h.log.Debug("cef.file_navigation.served", "module", moduleBrowser, "handle", int(page.handle), "gate_handle", int(owner),
			"status", out.status, "bytes", out.length, "mime", out.mime, "partial", out.partial, "cause", cause)
	}
	return out, true
}

// openedFileResponse takes over file: it is closed here or with its stream.
func openedFileResponse(file *localfile.Opened, rawURL, rangeHeader string) (externalOpen, error) {
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return externalOpen{}, err
	}
	if info.IsDir() {
		defer file.Close()
		body, err := folderPage(file, rawURL)
		return externalOpen{status: 200, mime: "text/html", body: body, length: int64(len(body))}, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return externalOpen{}, errors.New("not a regular file")
	}
	object := &objectserve.Object{File: file.File, Size: info.Size()}
	mime := fileMIME(file.Name(), object.Prefix(512))
	window, satisfiable := objectserve.ParseRange(rangeHeader, object.Size)
	if !satisfiable {
		object.Close()
		return refusal(416, fmt.Sprintf("bytes */%d", object.Size)), nil
	}
	out := externalOpen{status: 200, mime: mime, length: window.Length, partial: window.Partial, size: object.Size}
	if window.Partial {
		out.status, out.contentRange = 206, window.ContentRange(object.Size)
	}
	if window.Length == 0 {
		object.Close()
		return out, nil
	}
	handle, ok := streams.add(&extStream{obj: object, pos: window.Start, end: window.Start + window.Length, opened: time.Now()})
	if !ok {
		object.Close()
		return externalOpen{}, errors.New("too many files are being read")
	}
	out.handle = handle
	return out, nil
}

// webTypes are the types a page needs named exactly; the system's own table
// is not asked, because Windows lets any program change it.
var webTypes = map[string]string{
	".html": "text/html", ".htm": "text/html", ".xhtml": "application/xhtml+xml", ".xml": "text/xml", ".svg": "image/svg+xml",
	".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript", ".json": "application/json", ".map": "application/json",
	".wasm": "application/wasm", ".webmanifest": "application/manifest+json", ".pdf": "application/pdf", ".vtt": "text/vtt",
	".png": "image/png", ".apng": "image/apng", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg", ".mp3": "audio/mpeg", ".m4a": "audio/mp4",
	".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".flac": "audio/flac", ".mht": "multipart/related", ".mhtml": "multipart/related",
}

// fileMIME names a file's type by its ending, then by its first bytes. As in
// Chromium, a file is never taken for a web page by its content alone.
func fileMIME(name string, head []byte) string {
	if known, ok := webTypes[strings.ToLower(filepath.Ext(name))]; ok {
		return known
	}
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	if strings.HasPrefix(sniffed, "text/") {
		return "text/plain"
	}
	return sniffed
}

// folderPage shows the entries of a folder that the gate allows, never the
// folder's own list, and says how many the gate left out.
func folderPage(folder *localfile.Opened, rawURL string) ([]byte, error) {
	if folder.List == nil {
		return nil, errors.New("the gate did not say which entries may be shown")
	}
	listing, err := folder.List()
	if err != nil {
		return nil, err
	}
	entries := listing.Entries
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	base, _, _ := strings.Cut(rawURL, "?")
	base, _, _ = strings.Cut(base, "#")
	base = strings.TrimRight(base, "/") + "/"
	var page strings.Builder
	title := html.EscapeString(folder.Name())
	fmt.Fprintf(&page, "<!doctype html><meta charset=\"utf-8\"><title>Index of %s</title><h1>Index of %s</h1><ul>\n", title, title)
	for _, entry := range entries {
		name := entry.Name()
		link := base + url.PathEscape(name)
		if entry.IsDir() {
			name, link = name+"/", link+"/"
		}
		fmt.Fprintf(&page, "<li><a href=\"%s\">%s</a>\n", html.EscapeString(link), html.EscapeString(name))
	}
	page.WriteString("</ul>\n")
	if listing.Notice != "" {
		fmt.Fprintf(&page, "<p>%s</p>\n", html.EscapeString(listing.Notice))
	}
	return []byte(page.String()), nil
}
