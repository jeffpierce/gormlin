//go:build windows || darwin || linux

package cef

/*
#include <stdlib.h>
*/
import "C"

import (
	"io/fs"
	"log/slog"
	"net/url"
	"path"
	"strings"

	"github.com/jeffpierce/gormlin/internal/assets"
)

// ShellURL is the packaged application's exact CEF local document address.
// The bridge must still authenticate handle, main frame and request context.
const ShellURL = "gormlin://shell/index.html"

var shellNotFound = []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>Gormlin resource unavailable</title></head><body><h1>Gormlin resource unavailable</h1></body></html>")

func shellResource(rawURL string) ([]byte, string, int) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "gormlin" || parsed.Host != "shell" ||
		parsed.User != nil || parsed.ForceQuery ||
		parsed.RawPath != "" || parsed.Opaque != "" {
		return shellNotFound, "text/html", 404
	}
	name := strings.TrimPrefix(parsed.Path, "/")
	if name == "" {
		name = "index.html"
	}
	// Autorun and other shell launch parameters belong to the index document.
	// Asset URLs remain exact so a query never aliases an embedded file.
	if name != "index.html" && parsed.RawQuery != "" {
		return shellNotFound, "text/html", 404
	}
	if !fs.ValidPath(name) || path.Clean(name) != name ||
		(name != "index.html" && !strings.HasPrefix(name, "assets/")) {
		return shellNotFound, "text/html", 404
	}
	if strings.HasPrefix(name, "assets/favicon/") {
		return faviconAsset(rawURL)
	}
	var mime string
	switch path.Ext(name) {
	case ".html":
		mime = "text/html"
	case ".js":
		mime = "text/javascript"
	case ".css":
		mime = "text/css"
	case ".ttf":
		mime = "font/ttf"
	case ".woff":
		mime = "font/woff"
	case ".woff2":
		mime = "font/woff2"
	case ".svg":
		mime = "image/svg+xml"
	case ".png":
		mime = "image/png"
	case ".webp":
		mime = "image/webp"
	case ".json":
		mime = "application/json"
	default:
		return shellNotFound, "text/html", 404
	}
	if assets.IsPlaceholder(assets.Bundle()) {
		return shellNotFound, "text/html", 503
	}
	body, err := fs.ReadFile(assets.Bundle(), name)
	if err != nil || len(body) == 0 || len(body) > maxHomeResourceBytes {
		return shellNotFound, "text/html", 404
	}
	return body, mime, 200
}

//export goCefShellLookup
func goCefShellLookup(rawURL *C.ushort, rawLen C.int, bodyOut **C.uchar,
	bodyLen *C.int, mimeOut **C.char, statusOut *C.int) C.int {
	if rawURL == nil || rawLen < 0 || rawLen > 4096 || bodyOut == nil ||
		bodyLen == nil || mimeOut == nil || statusOut == nil {
		return 0
	}
	body, mime, status := shellResource(decodeUTF16(rawURL, rawLen))
	accepted := len(body) > 0 && len(body) <= maxHomeResourceBytes && mime != "" &&
		status >= 100 && status <= 599
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.shell.resource", "module", moduleBrowser, "receipt", true,
			"status", status, "bytes", len(body), "mime", mime, "accepted", accepted)
	} else {
		slog.Info("cef.shell.resource", "module", moduleBrowser,
			"status", status, "bytes", len(body), "mime", mime, "accepted", accepted)
	}
	if !accepted {
		return 0
	}
	mem := C.CBytes(body)
	if mem == nil {
		return 0
	}
	mimeMem := C.CString(mime)
	if mimeMem == nil {
		C.free(mem)
		return 0
	}
	*bodyOut = (*C.uchar)(mem)
	*bodyLen = C.int(len(body))
	*mimeOut = mimeMem
	*statusOut = C.int(status)
	return 1
}
