package lanui

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/assets"
)

var (
	ErrAssetsUnavailable = errors.New("lanui: packaged assets are unavailable")
	ErrAssetsPlaceholder = errors.New("lanui: packaged assets contain only the build placeholder")
)

// AssetHandler serves public files from the supplied packaged filesystem.
// It refuses an unbuilt bundle at construction, before any page is served.
func AssetHandler(fsys fs.FS) (http.Handler, error) {
	if fsys == nil {
		return nil, ErrAssetsUnavailable
	}
	if assets.IsPlaceholder(fsys) {
		return nil, fmt.Errorf("%w; run tools/build.ps1 to build the frontend", ErrAssetsPlaceholder)
	}
	info, err := fs.Stat(fsys, "index.html")
	if err != nil {
		return nil, errors.Join(ErrAssetsUnavailable, err)
	}
	if !info.Mode().IsRegular() {
		return nil, ErrAssetsUnavailable
	}
	cache := &assetCache{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, fsys, cache)
	}), nil
}

func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, cache *assetCache) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	name = strings.TrimSuffix(name, "/")
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) || path.Clean(name) != name || strings.Contains(name, `\`) {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(fsys, name)
	// Extensionless paths are application routes. Missing files with an
	// extension remain 404s, so a missing script never becomes HTML.
	if errors.Is(err, fs.ErrNotExist) && path.Ext(name) == "" {
		name = "index.html"
		info, err = fs.Stat(fsys, name)
	}
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Default().Error("lanui.asset.failed", "cause_type", "stat_failed", "cause", err.Error(), "asset", name)
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	a, err := cache.load(fsys, name, info)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		slog.Default().Error("lanui.asset.failed", "cause_type", "read_failed", "cause", err.Error(), "asset", name)
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", a.cache)
	h.Set("ETag", a.etag)
	h.Add("Vary", "Accept-Encoding")
	if etagMatches(r.Header.Get("If-None-Match"), a.etag) {
		w.WriteHeader(http.StatusNotModified)
		slog.Default().Debug("lanui.asset.served", "module", "lanui", "asset", name, "status", http.StatusNotModified,
			"cache", a.cache, "decision", "etag_match_not_modified")
		return
	}
	body, encoding := a.body, "identity"
	if a.gz != nil && acceptsGzip(r) {
		body, encoding = a.gz, "gzip"
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	slog.Default().Debug("lanui.asset.served", "module", "lanui", "asset", name, "status", http.StatusOK,
		"encoding", encoding, "bytes", len(body), "raw_bytes", len(a.body), "cache", a.cache, "hashed", a.hashed,
		"gzip_available", a.gz != nil, "accept_encoding", r.Header.Get("Accept-Encoding"))
}
