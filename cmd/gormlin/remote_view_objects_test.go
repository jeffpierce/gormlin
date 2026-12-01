package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func TestLANObjectRangeOverTheOldCap(t *testing.T) {
	root := filepath.Join(t.TempDir(), "objects")
	size := (33 << 20) + 11
	body := make([]byte, size)
	for i := range body {
		body[i] = byte(i*13 + i>>10)
	}
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	dir := filepath.Join(root, "sha256", digest[:2], digest[2:4])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, digest), body, 0o600); err != nil {
		t.Fatal(err)
	}
	v := &remoteView{w: &windowStartup{objects: &objects.Store{Root: root}, log: slog.Default()}}
	srv := httptest.NewServer(http.HandlerFunc(v.mediaObject))
	defer srv.Close()
	url := srv.URL + "/lan/objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest

	get := func(rangeHeader, query string) (*http.Response, []byte) {
		req, _ := http.NewRequest(http.MethodGet, url+query, nil)
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, data
	}
	resp, data := get("", "")
	if resp.StatusCode != 200 || !bytes.Equal(data, body) || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("whole object: status=%d len=%d accept-ranges=%q", resp.StatusCode, len(data), resp.Header.Get("Accept-Ranges"))
	}
	start := int64(32<<20) + 1
	resp, data = get(fmt.Sprintf("bytes=%d-%d", start, start+99), "")
	if resp.StatusCode != 206 || !bytes.Equal(data, body[start:start+100]) ||
		resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, start+99, size) {
		t.Fatalf("range: status=%d len=%d content-range=%q", resp.StatusCode, len(data), resp.Header.Get("Content-Range"))
	}
	resp, _ = get(fmt.Sprintf("bytes=%d-", size+5), "")
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", size) {
		t.Fatalf("unsatisfiable: status=%d content-range=%q", resp.StatusCode, resp.Header.Get("Content-Range"))
	}
	resp, _ = get("bytes=0-9", "?download=1&filename=clip.bin")
	if resp.StatusCode != 206 || resp.Header.Get("Content-Disposition") != `attachment; filename=clip.bin` {
		t.Fatalf("download range: status=%d disposition=%q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	head, _ := http.NewRequest(http.MethodHead, url, nil)
	hr, err := http.DefaultClient.Do(head)
	if err != nil {
		t.Fatal(err)
	}
	hr.Body.Close()
	if hr.StatusCode != 200 || hr.ContentLength != int64(size) {
		t.Fatalf("HEAD: status=%d length=%d", hr.StatusCode, hr.ContentLength)
	}
	for _, bad := range []string{"/lan/objects/sha256/00/00/" + digest, "/lan/objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/../" + digest, "/lan/objects/sha256/aa/bb/" + digest[:10]} {
		r, err := http.Get(srv.URL + bad)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("%s served with %d", bad, r.StatusCode)
		}
	}
}
