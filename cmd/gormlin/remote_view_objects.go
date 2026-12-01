package main

import (
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/objectserve"
)

// mediaObject streams one content-addressed object with HTTP Range support, so
// audio, video and PDFs seek and a 128 MiB artifact is never held in memory.
// The address is validated by objectserve (sha256/aa/bb/<digest>, rebuilt under
// the objects root); nothing outside that root can be named.
func (v *remoteView) mediaObject(w http.ResponseWriter, r *http.Request) {
	if !mediaMethod(w, r) {
		return
	}
	digest, ok := objectserve.DigestFromParts(strings.Split(strings.TrimPrefix(r.URL.Path, "/lan/objects/"), "/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	obj, err := objectserve.Open(v.w.objects.Root, digest)
	switch {
	case errors.Is(err, objectserve.ErrNotFound), errors.Is(err, objectserve.ErrInvalid):
		http.NotFound(w, r)
		return
	case errors.Is(err, objectserve.ErrTooLarge):
		v.w.log.Warn("remote media refused", "module", "bridge", "stage", "object_too_large", "digest", digest)
		http.Error(w, "object too large", http.StatusRequestEntityTooLarge)
		return
	case err != nil:
		v.mediaFailure(w, "object_open", err)
		return
	}
	defer obj.Close()
	prefix := obj.Prefix(64 << 10)
	h := w.Header()
	contentType := objectserve.SniffMIME(prefix, obj.Size > int64(len(prefix)))
	h.Set("Content-Type", contentType)
	if contentType == objectserve.SVGMIME {
		h.Set("Content-Security-Policy", objectserve.SVGCSP)
	}
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("download") == "1" {
		filename := r.URL.Query().Get("filename")
		if filename == "" {
			filename = "gormlin-object"
		}
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	// ServeContent answers Range with 206/416, HEAD without a body and sets
	// Accept-Ranges and Content-Length; the file is read lazily per range.
	http.ServeContent(w, r, "", time.Time{}, obj.File)
}
