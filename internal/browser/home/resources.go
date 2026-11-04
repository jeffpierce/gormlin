package home

import (
	_ "embed"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/assets"
)

//go:embed home.html
var homeHTML []byte

var (
	fontOnce sync.Once
	fonts    map[string][]byte
	fontErr  error
)

func statusDocument(title, message string) []byte {
	return []byte(strings.NewReplacer("Gormlin Home", title,
		"Search or enter a URL in the field above.<br>Use @ to choose an agent, / to search, or &gt; for browser commands.", message).Replace(string(homeHTML)))
}

func assetFont(pattern, key string) {
	matches, err := fs.Glob(assets.Bundle(), pattern)
	if err != nil || len(matches) != 1 {
		fontErr = fmt.Errorf("home: expected one embedded %s font, found %d", key, len(matches))
		return
	}
	fonts[key], fontErr = fs.ReadFile(assets.Bundle(), matches[0])
}

func loadFonts() {
	fontOnce.Do(func() {
		fonts = make(map[string][]byte, 2)
		assetFont("assets/Inter-400-*.ttf", "Inter-400")
		if fontErr != nil {
			return
		}
		assetFont("assets/Inter-600-*.ttf", "Inter-600")
	})
}

func isHomeHost(parsed *url.URL) bool {
	return parsed.Scheme == "gormlin" && parsed.Host == "home" && parsed.User == nil && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.RawPath == "" && parsed.Opaque == ""
}

func localNotFound() ([]byte, string, int) {
	return statusDocument("Local document not found", "The requested Gormlin document does not exist. Use Home in the toolbar to return."), "text/html; charset=utf-8", 404
}

// Lookup serves only the fixed native Home document and its fixed font URLs.
// URL fragments are client-side and therefore ignored; query strings are not.
func Lookup(rawURL string) (body []byte, mime string, status int) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !isHomeHost(parsed) {
		return localNotFound()
	}
	switch parsed.Path {
	case "", "/":
		return append([]byte(nil), homeHTML...), "text/html; charset=utf-8", 200
	case "/fonts/Inter-400.ttf", "/fonts/Inter-600.ttf":
		loadFonts()
		if fontErr != nil {
			return statusDocument("Local resource unavailable", "A packaged Home resource could not be loaded."), "text/html; charset=utf-8", 500
		}
		key := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/fonts/"), ".ttf")
		return append([]byte(nil), fonts[key]...), "font/ttf", 200
	default:
		if cause, ok := strings.CutPrefix(parsed.Path, "/secure-blocked/"); ok {
			return secureBlocked(cause)
		}
		return localNotFound()
	}
}

// secureBlocked is the page a secure tab shows instead of an origin outside
// its reach. cause is a stable snake_case code; anything else is not echoed.
func secureBlocked(cause string) ([]byte, string, int) {
	valid := cause != "" && len(cause) <= 64
	for _, r := range cause {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			valid = false
		}
	}
	if !valid {
		cause = "unknown"
	}
	return statusDocument("Blocked in secure tab",
			"This site is outside what this secure tab may reach. Cause: "+cause+
				".<br>Use Back to return, or open the site in a normal tab if it holds no protected data."),
		"text/html; charset=utf-8", 403
}
