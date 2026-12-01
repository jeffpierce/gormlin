package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func (v *remoteView) mediaArtifact(w http.ResponseWriter, r *http.Request) {
	if !mediaMethod(w, r) {
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/lan/artifacts/"), "/")
	if len(parts) != 2 || !remoteResourcePart(parts[0]) || !remoteResourcePart(parts[1]) {
		http.NotFound(w, r)
		return
	}
	contentType := ""
	switch strings.ToLower(filepath.Ext(parts[1])) {
	case ".png":
		contentType = "image/png"
	case ".jpg", ".jpeg":
		contentType = "image/jpeg"
	case ".gif":
		contentType = "image/gif"
	case ".webp":
		contentType = "image/webp"
	default:
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(v.w.d.cfg.DataRoot, "artifacts", parts[0], parts[1])
	info, err := os.Lstat(path)
	if err != nil {
		v.mediaFailure(w, "artifact_stat", err)
		return
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > objects.MaxSize {
		v.mediaFailure(w, "artifact_invalid", fmt.Errorf("nonregular, empty or oversized artifact"))
		return
	}
	body, err := os.ReadFile(path)
	if err != nil {
		v.mediaFailure(w, "artifact_read", err)
		return
	}
	if int64(len(body)) > objects.MaxSize {
		v.mediaFailure(w, "artifact_grew", fmt.Errorf("artifact exceeds size limit"))
		return
	}
	serveRemoteMedia(w, r, body, contentType)
}

func remoteResourcePart(part string) bool {
	return part != "" && part != "." && part != ".." && !strings.ContainsAny(part, "/\\:*?\"<>|\x00")
}
func mediaMethod(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}
func serveRemoteMedia(w http.ResponseWriter, r *http.Request, body []byte, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}
func (v *remoteView) mediaFailure(w http.ResponseWriter, stage string, err error) {
	v.w.log.Warn("remote media unavailable", "module", "bridge", "stage", stage, "cause", err)
	if os.IsNotExist(err) {
		http.NotFound(w, nil)
		return
	}
	http.Error(w, "media unavailable", http.StatusInternalServerError)
}
