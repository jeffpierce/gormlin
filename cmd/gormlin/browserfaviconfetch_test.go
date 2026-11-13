package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var png1x1, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

func guard() *egress.Guard {
	return &egress.Guard{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, Log: slog.Default()}
}

// Prevents a page-chosen icon address from reaching metadata/link-local
// services, and an oversize or non-image body from reaching the shell.
func TestFetchFaviconImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Write(png1x1)
		case "/big.png":
			w.Write(append(append([]byte{}, png1x1...), bytes.Repeat([]byte{0}, maxFaviconBytes)...))
		case "/page.html":
			w.Write([]byte("<html><script>alert(1)</script></html>"))
		case "/a.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`))
		case "/hop":
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
		case "/busy.png":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cases := []struct{ path, cause string }{
		{"/ok.png", ""}, {"/a.svg", ""}, {"/big.png", "too_large"}, {"/page.html", "not_an_image"},
		{"/missing", "http_status"}, {"/busy.png", "http_unavailable"}, {"/hop", "egress_denied"},
	}
	for _, c := range cases {
		data, cause, err := fetchFaviconImage(context.Background(), guard(), srv.URL+c.path)
		if cause != c.cause {
			t.Errorf("%s: cause %q (%v), want %q", c.path, cause, err, c.cause)
		}
		if c.cause == "" && !strings.HasPrefix(data, "data:image/") {
			t.Errorf("%s: not a data image: %.30s", c.path, data)
		}
	}
	if _, cause, _ := fetchFaviconImage(context.Background(), guard(), "http://169.254.169.254/favicon.ico"); cause != "egress_denied" {
		t.Errorf("metadata address cause %q, want egress_denied", cause)
	}
	if _, cause, _ := fetchFaviconImage(context.Background(), nil, srv.URL+"/ok.png"); cause != "egress_unwired" {
		t.Errorf("nil guard cause %q", cause)
	}
}
