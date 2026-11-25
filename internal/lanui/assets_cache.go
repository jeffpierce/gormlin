package lanui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Vite names built files assets/<name>-<8 character content hash>.<ext>: the name changes
// whenever the content does, so a phone may keep such a file forever.
var hashedAssetName = regexp.MustCompile(`^assets/.+-[A-Za-z0-9_-]{8}\.[A-Za-z0-9]+$`)

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache" // keep a copy, but ask (If-None-Match) before using it
	minGzipBytes    = 1024
)

var compressibleExt = map[string]bool{".js": true, ".css": true, ".html": true, ".json": true, ".svg": true,
	".txt": true, ".map": true, ".xml": true, ".ttf": true, ".otf": true, ".wasm": true}

// servedAsset is one bundle file prepared once: its type, validator and, when it
// pays, the gzip form. The bundle is embedded and does not change while running; a
// different size or modification time (a development directory) rebuilds the entry.
type servedAsset struct {
	size   int64
	mod    time.Time
	body   []byte
	gz     []byte
	etag   string
	ctype  string
	cache  string
	hashed bool
}

type assetCache struct {
	mu    sync.Mutex
	items map[string]*servedAsset
}

func (c *assetCache) load(fsys fs.FS, name string, info fs.FileInfo) (*servedAsset, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.items[name]; a != nil && a.size == info.Size() && a.mod.Equal(info.ModTime()) {
		return a, nil
	}
	body, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	a := &servedAsset{size: info.Size(), mod: info.ModTime(), body: body,
		etag: `W/"` + hex.EncodeToString(sum[:12]) + `"`, hashed: hashedAssetName.MatchString(name)}
	a.cache = cacheRevalidate
	if a.hashed {
		a.cache = cacheImmutable
	}
	if a.ctype = mime.TypeByExtension(path.Ext(name)); a.ctype == "" {
		a.ctype = http.DetectContentType(body)
	}
	if compressibleExt[path.Ext(name)] && len(body) >= minGzipBytes {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(body); err == nil && zw.Close() == nil && buf.Len() < len(body) {
			a.gz = buf.Bytes()
		}
	}
	if c.items == nil {
		c.items = map[string]*servedAsset{}
	}
	c.items[name] = a
	return a, nil
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(token), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

func etagMatches(header, etag string) bool {
	for _, tag := range strings.Split(header, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}
