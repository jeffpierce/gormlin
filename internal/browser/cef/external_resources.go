//go:build windows || darwin || linux

package cef

/*
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"unsafe"
)

const maxExternalResourceBytes = 32 << 20

type externalRoots struct{ artifacts, objects string }

var shellExternalRoots atomic.Pointer[externalRoots]

// ConfigureShellResources is called before CEF startup. These directories
// back two exact HTTPS hosts in the shell request context only; the Browser
// content context never registers these handlers.
func ConfigureShellResources(artifactsHost, artifactsDir, objectsDir string) error {
	if artifactsHost != "gormlin-artifacts" {
		return fmt.Errorf("cef: artifact host must be gormlin-artifacts")
	}
	artifacts, err := canonicalDirectory(artifactsDir)
	if err != nil {
		return fmt.Errorf("cef: artifact root: %w", err)
	}
	objects, err := canonicalDirectory(objectsDir)
	if err != nil {
		return fmt.Errorf("cef: object root: %w", err)
	}
	shellExternalRoots.Store(&externalRoots{artifacts: artifacts, objects: objects})
	return nil
}

func canonicalDirectory(raw string) (string, error) {
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("root must be absolute")
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(raw))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("root is not a directory")
	}
	return root, nil
}

func externalResource(rawURL string, kind int) ([]byte, string, string, int) {
	roots := shellExternalRoots.Load()
	if roots == nil || !utf8.ValidString(rawURL) {
		return externalError(404)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		(kind != 2 && (u.RawQuery != "" || u.ForceQuery)) {
		return externalError(404)
	}
	var root, mime string
	download, filename := false, ""
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	switch kind {
	case 1:
		if u.Host != "gormlin-artifacts" || len(parts) != 2 ||
			!safeResourcePart(parts[0]) || !safeResourcePart(parts[1]) {
			return externalError(404)
		}
		root = roots.artifacts
		switch strings.ToLower(filepath.Ext(parts[1])) {
		case ".png":
			mime = "image/png"
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".gif":
			mime = "image/gif"
		case ".webp":
			mime = "image/webp"
		default:
			return externalError(404)
		}
	case 2:
		if u.Host != "gormlin-objects" || len(parts) != 4 || parts[0] != "sha256" ||
			len(parts[1]) != 2 || len(parts[2]) != 2 || len(parts[3]) != 64 ||
			!lowerHex(parts[3]) || parts[1] != parts[3][:2] || parts[2] != parts[3][2:4] {
			return externalError(404)
		}
		var validQuery bool
		download, filename, validQuery = externalObjectDownload(u)
		if !validQuery {
			return externalError(404)
		}
		root, mime = roots.objects, "application/octet-stream"
	default:
		return externalError(404)
	}
	path := filepath.Join(append([]string{root}, parts...)...)
	file, err := os.Open(path)
	if err != nil {
		return externalError(404)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return externalError(404)
	}
	if info.Size() > maxExternalResourceBytes {
		return externalError(413)
	}
	body, err := io.ReadAll(io.LimitReader(file, maxExternalResourceBytes+1))
	if err != nil || (len(body) == 0 && kind != 2) {
		return externalError(404)
	}
	if len(body) > maxExternalResourceBytes {
		return externalError(413)
	}
	if kind == 2 {
		mime = externalResourceMIME(body)
	}
	disposition := ""
	if download {
		disposition = externalDownloadDisposition(filename, mime)
		if disposition == "" {
			return externalError(404)
		}
	}
	return body, mime, disposition, 200
}

func safeResourcePart(part string) bool {
	return part != "" && part != "." && part != ".." &&
		!strings.ContainsAny(part, "/\\:*?\"<>|\x00") && utf8.ValidString(part)
}

func lowerHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func externalError(status int) ([]byte, string, string, int) {
	return []byte("resource unavailable"), "text/plain", "", status
}

//export goCefExternalLookup
func goCefExternalLookup(rawURL *C.ushort, rawLen C.int, kind C.int,
	bodyOut **C.uchar, bodyLen *C.int, mimeOut **C.char,
	dispositionOut **C.char, statusOut *C.int) C.int {
	if rawURL == nil || rawLen < 0 || rawLen > 4096 || bodyOut == nil ||
		bodyLen == nil || mimeOut == nil || dispositionOut == nil || statusOut == nil {
		return 0
	}
	started := time.Now()
	body, mime, disposition, status := externalResource(decodeUTF16(rawURL, rawLen), int(kind))
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.shell.external_resource", "module", moduleBrowser,
			"receipt", true, "kind", int(kind), "status", status,
			"bytes", len(body), "duration_ms", time.Since(started).Milliseconds())
	}
	allocation := body
	if len(allocation) == 0 {
		allocation = []byte{0} // Stable allocation for a valid zero-byte object.
	}
	mem := C.CBytes(allocation)
	if mem == nil {
		return 0
	}
	mimeMem := C.CString(mime)
	if mimeMem == nil {
		C.free(mem)
		return 0
	}
	dispositionMem := C.CString(disposition)
	if dispositionMem == nil {
		C.free(mem)
		C.free(unsafe.Pointer(mimeMem))
		return 0
	}
	*bodyOut, *bodyLen = (*C.uchar)(mem), C.int(len(body))
	*mimeOut, *dispositionOut, *statusOut = mimeMem, dispositionMem, C.int(status)
	return 1
}
