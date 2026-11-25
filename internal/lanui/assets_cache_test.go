package lanui

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAssetHandlerGzipAndCaching(t *testing.T) {
	big := strings.Repeat("console.log('phone');\n", 400)
	h, err := AssetHandler(fstest.MapFS{
		"index.html":             {Data: []byte("<html>" + big + "</html>")},
		"assets/App-AbCd_-12.js": {Data: []byte(big)},
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(target, accept, match string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		if match != "" {
			req.Header.Set("If-None-Match", match)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	js := get("/assets/App-AbCd_-12.js", "gzip, br", "")
	if js.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(js.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("hashed asset headers = %v", js.Header())
	}
	zr, err := gzip.NewReader(js.Body)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(zr); string(body) != big {
		t.Fatal("gzip body does not round trip")
	}
	if plain := get("/assets/App-AbCd_-12.js", "", ""); plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != big {
		t.Fatal("client without gzip must get the plain file")
	}
	index := get("/", "gzip", "")
	if index.Header().Get("Cache-Control") != "no-cache" || index.Header().Get("ETag") == "" {
		t.Fatalf("index headers = %v", index.Header())
	}
	if again := get("/", "gzip", index.Header().Get("ETag")); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("matching ETag status = %d", again.Code)
	}
}
