package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The shell is Gormlin's trusted document. A page-reported icon address is
// fetched here, by the host, through the egress guard, and only the resulting
// bounded image bytes (as a data: URL) reach the shell.
const (
	maxFaviconBytes     = 256 * 1024
	faviconFetchTimeout = 10 * time.Second
	faviconMaxRedirects = 3
	faviconCacheEntries = 128
	// faviconAgent keys the egress policy row for host-made icon fetches. It
	// names no agent, so the default policy applies (metadata, link-local and
	// Gormlin's own ports refused).
	faviconAgent = "host-favicon"
)

// faviconResult is one cached fetch outcome. cause is "" for an icon and the
// typed refusal otherwise; a refusal that retrying cannot change is cached so a
// page that keeps reporting the same bad icon is not refetched.
type faviconResult struct {
	dataURL string
	cause   string
}

// faviconRetryable reports a refusal the network or server may lift (no
// connection yet, a captive portal, a 5xx or rate limit, a cut-off body). It
// is never cached, and the next report of that icon fetches again.
func faviconRetryable(cause string) bool {
	return cause == "fetch_failed" || cause == "http_unavailable" || cause == "read_failed"
}

// faviconStatusRetryable is a response status a later request may not get.
func faviconStatusRetryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly ||
		status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// faviconCache holds fetch outcomes for the session, in memory, keyed by the
// icon address (which fixes its origin).
type faviconCache struct {
	mu      sync.Mutex
	entries map[string]faviconResult
}

func (c *faviconCache) get(key string) (faviconResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.entries[key]
	return r, ok
}

// put stores a result; a full cache is emptied whole and says so.
func (c *faviconCache) put(key string, r faviconResult, log *slog.Logger) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= faviconCacheEntries {
		if len(c.entries) > 0 {
			log.Info("browser favicon cache full, emptied", "module", string(seam.ModuleBrowser), "entries", len(c.entries))
		}
		c.entries = map[string]faviconResult{}
	}
	c.entries[key] = r
}

// fetchFaviconImage fetches one icon through the guard. A non-empty cause is
// the typed reason it was refused; err carries the detail.
func fetchFaviconImage(ctx context.Context, guard *egress.Guard, raw string) (dataURL, cause string, err error) {
	if guard == nil {
		return "", "egress_unwired", errors.New("no egress guard is wired, so the icon address cannot be checked")
	}
	ctx, cancel := context.WithTimeout(ctx, faviconFetchTimeout)
	defer cancel()
	if err := guard.CheckURL(ctx, faviconAgent, raw); err != nil {
		return "", egressErrorCode(err), err
	}
	client := &http.Client{
		Transport: &http.Transport{DialContext: guard.Dialer(faviconAgent), Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > faviconMaxRedirects {
				return errors.New("too many redirects")
			}
			if reason := validFaviconURL(req.URL.String()); reason != "" {
				return fmt.Errorf("redirect target refused: %s", reason)
			}
			return guard.CheckURL(req.Context(), faviconAgent, req.URL.String())
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", "bad_request", err
	}
	req.Header.Set("Accept", "image/*")
	resp, err := client.Do(req)
	if err != nil {
		var denied *egress.Denied
		if errors.As(err, &denied) {
			return "", "egress_denied", err
		}
		return "", "fetch_failed", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if faviconStatusRetryable(resp.StatusCode) {
			return "", "http_unavailable", fmt.Errorf("status %d", resp.StatusCode)
		}
		return "", "http_status", fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFaviconBytes+1))
	if err != nil {
		return "", "read_failed", err
	}
	if len(body) > maxFaviconBytes {
		return "", "too_large", fmt.Errorf("more than %d bytes", maxFaviconBytes)
	}
	mime, ok := faviconMime(body, resp.Header.Get("Content-Type"))
	if !ok {
		return "", "not_an_image", fmt.Errorf("content is %q", http.DetectContentType(body))
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(body), "", nil
}

// faviconMime decides the image type from the bytes themselves. SVG has no
// byte signature, so it additionally needs the server to say image/svg+xml.
func faviconMime(body []byte, header string) (string, bool) {
	sniffed := http.DetectContentType(body)
	switch sniffed {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/bmp":
		return sniffed, true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(header)), "image/svg+xml") &&
		(strings.HasPrefix(sniffed, "text/xml") || strings.HasPrefix(sniffed, "text/plain")) {
		return "image/svg+xml", true
	}
	return "", false
}

// loadFavicon resolves the icon the page reported for a tab and gives the
// shell the fetched image. Runs off the event path; the tab keeps its
// placeholder until the image is in hand.
func (b *browserWiring) loadFavicon(handle cef.Handle, source string, apply func(dataURL string)) {
	if hit, ok := b.favicons.get(source); ok {
		b.log.Debug("browser favicon cache hit", "module", string(seam.ModuleBrowser), "refused", hit.cause != "")
		if hit.cause == "" {
			apply(hit.dataURL)
		}
		return
	}
	started := time.Now()
	dataURL, cause, err := fetchFaviconImage(context.Background(), b.egress, source)
	if cause != "" {
		b.log.Info("browser favicon refused", "module", string(seam.ModuleBrowser), "tab_handle", handle, "icon_host", faviconHost(source),
			"cause", cause, "detail", err.Error(), "retry_on_next_report", faviconRetryable(cause), "duration_ms", time.Since(started).Milliseconds())
	} else {
		b.log.Debug("browser favicon fetched", "module", string(seam.ModuleBrowser), "tab_handle", handle, "icon_host", faviconHost(source),
			"bytes", len(dataURL), "duration_ms", time.Since(started).Milliseconds())
	}
	if faviconRetryable(cause) {
		b.forgetFaviconSource(handle, source)
		return
	}
	b.favicons.put(source, faviconResult{dataURL: dataURL, cause: cause}, b.log)
	if cause == "" {
		apply(dataURL)
	}
}

// faviconHost is the icon address's host only; the path and query may carry
// tokens and stay out of logs.
func faviconHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "unparseable"
	}
	return u.Host
}
