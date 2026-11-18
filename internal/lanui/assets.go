package lanui

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, fsys)
	}), nil
}

func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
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
	body, err := fs.ReadFile(fsys, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		slog.Default().Error("lanui.asset.failed", "cause_type", "read_failed", "cause", err.Error(), "asset", name)
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
