// Package systemone is Gormlin's client for the decision model on the
// operator's local Ollama: its status (/api/version, /api/tags, /api/ps), one
// decision per message (/v1/systemone) and the operator's Download action
// (/api/pull). It calls only the local Ollama and never logs message text.
// It implements routing.Decider; the question it asks is internal/routing
// question.go.
package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DefaultURL is the operator's local Ollama when no URL is configured.
const DefaultURL = "http://127.0.0.1:11434"

// statusTimeout bounds each status read; they are small local calls.
const statusTimeout = 2 * time.Second

// Config is the client's fixed setup. Digest is the pinned manifest digest
// (routing.DecisionModelDigest unless a test-only launch flag replaced it).
type Config struct {
	// URL reads the configured Ollama URL at each call (url.go); BaseURL is
	// used when URL is nil or returns "".
	URL          func(context.Context) string
	BaseURL      string
	Digest       string
	DigestSource string
	// Lifetime bounds an operator-started download.
	Lifetime context.Context
	Log      *slog.Logger
}

// Client is the decision model on the local Ollama.
type Client struct {
	url                        func(context.Context) string
	base, digest, digestSource string
	lifetime                   context.Context
	http                       *http.Client
	log                        *slog.Logger
	mu                         sync.Mutex
	pull                       *routing.DeciderPull
	lastCause                  string
	lastSeen                   bool
}

func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultURL
	}
	if cfg.Digest == "" {
		cfg.Digest, cfg.DigestSource = routing.DecisionModelDigest, "build"
	}
	if cfg.Lifetime == nil {
		cfg.Lifetime = context.Background()
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	// Local calls only: no proxy, and each request carries its own deadline.
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: statusTimeout}).DialContext, MaxIdleConns: 4}
	return &Client{url: cfg.URL, base: strings.TrimRight(cfg.BaseURL, "/"), digest: cfg.Digest, digestSource: cfg.DigestSource,
		lifetime: cfg.Lifetime, http: &http.Client{Transport: transport},
		log: cfg.Log.With(seam.LogKeyModule, string(seam.ModuleRouting))}
}

func (c *Client) pinned(base string) routing.DeciderStatus {
	return routing.DeciderStatus{Model: routing.DecisionModel, Digest: c.digest, DownloadBytes: routing.DecisionModelBytes,
		DigestSource: c.digestSource, OllamaURL: base, KeepAlive: routing.DecisionKeepAlive}
}

// Status reads Ollama's version and the pinned model's presence. It changes
// nothing on the operator's machine.
func (c *Client) Status(ctx context.Context) routing.DeciderStatus {
	base := c.baseURL(ctx)
	out := c.pinned(base)
	out.Pull = c.pullSnapshot()
	if !localURL(base) {
		out.Cause, out.Message = routing.DeciderNotLocal, fmt.Sprintf(
			"Auto asks only this machine's Ollama; the configured Ollama URL %s is not this machine. Point it at localhost to use Auto.", base)
		return c.noted(out)
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := c.getJSON(ctx, "/api/version", 1<<12, &version); err != nil {
		out.Cause, out.Message = routing.DeciderUnreachable, fmt.Sprintf(
			"Auto decides each message with %s on this machine's Ollama (%s), which could not be reached (%s). Start Ollama to use Auto.",
			routing.DecisionModel, base, netCause(err))
		return c.noted(out)
	}
	out.OllamaVersion = version.Version
	if !versionAtLeast(version.Version, routing.MinOllamaVersion) {
		out.Cause, out.Message = routing.DeciderTooOld, fmt.Sprintf(
			"This machine runs Ollama %s; %s needs Ollama %s or newer. Update Ollama to use Auto.",
			version.Version, routing.DecisionModel, routing.MinOllamaVersion)
		return c.noted(out)
	}
	found, err := c.tagDigest(ctx)
	switch {
	case err != nil:
		out.Cause, out.Message = routing.DeciderStatusFailed, fmt.Sprintf("Ollama's model list could not be read (%s).", netCause(err))
	case found == "":
		out.Cause, out.CanDownload = routing.DeciderModelAbsent, true
		out.Message = fmt.Sprintf("The decision model %s is not in this machine's Ollama. Download it (%s) to use Auto.",
			routing.DecisionModel, sizeText(routing.DecisionModelBytes))
	case found != c.digest:
		out.Cause, out.CanDownload, out.FoundDigest = routing.DeciderDigestOther, true, found
		out.Message = fmt.Sprintf("Ollama's %s is %s, not the pinned %s, so Gormlin does not ask it. Download the pinned model to use Auto.",
			routing.DecisionModel, shortDigest(found), shortDigest(c.digest))
	default:
		out.Ready = true
		out.ResidentBytes = c.residency(ctx).Bytes
	}
	return c.noted(out)
}

// noted logs each change of the decider's status once (INFO); the WARN for
// an operator who sends on Auto is written where the send is refused.
func (c *Client) noted(status routing.DeciderStatus) routing.DeciderStatus {
	c.mu.Lock()
	changed := !c.lastSeen || c.lastCause != status.Cause
	c.lastSeen, c.lastCause = true, status.Cause
	c.mu.Unlock()
	if changed {
		c.log.Info("routing: decision model status", "receipt", true, "ready", status.Ready, "cause", status.Cause,
			"decision_model", status.Model, "model_digest", status.Digest, "digest_source", status.DigestSource,
			"found_digest", status.FoundDigest, "ollama_url", status.OllamaURL, "ollama_version", status.OllamaVersion,
			"min_ollama_version", routing.MinOllamaVersion)
	}
	return status
}

type tagList struct {
	Models []struct {
		Name   string `json:"name"`
		Model  string `json:"model"`
		Digest string `json:"digest"`
	} `json:"models"`
}

// tagDigest is the manifest digest Ollama holds for the decision model's
// tag, "sha256:<hex>", or "" when the tag is absent.
func (c *Client) tagDigest(ctx context.Context) (string, error) {
	var tags tagList
	if err := c.getJSON(ctx, "/api/tags", 4<<20, &tags); err != nil {
		return "", err
	}
	for _, model := range tags.Models {
		if model.Name == routing.DecisionModel || model.Model == routing.DecisionModel {
			return "sha256:" + strings.TrimPrefix(model.Digest, "sha256:"), nil
		}
	}
	return "", nil
}

// resident is what Ollama's /api/ps lists for the pinned model.
type resident struct {
	Loaded    bool
	Bytes     int64
	VRAMBytes int64
	ExpiresAt string
}

// residency reads whether Ollama lists the pinned model as loaded (/api/ps),
// how much memory it holds and when it would be unloaded.
func (c *Client) residency(ctx context.Context) resident {
	var ps struct {
		Models []struct {
			Name      string `json:"name"`
			Model     string `json:"model"`
			Digest    string `json:"digest"`
			Size      int64  `json:"size"`
			SizeVRAM  int64  `json:"size_vram"`
			ExpiresAt string `json:"expires_at"`
		} `json:"models"`
	}
	if err := c.getJSON(ctx, "/api/ps", 1<<20, &ps); err != nil {
		return resident{}
	}
	for _, model := range ps.Models {
		if (model.Name == routing.DecisionModel || model.Model == routing.DecisionModel) && "sha256:"+strings.TrimPrefix(model.Digest, "sha256:") == c.digest {
			return resident{Loaded: true, Bytes: model.Size, VRAMBytes: model.SizeVRAM, ExpiresAt: model.ExpiresAt}
		}
	}
	return resident{}
}

// loaded reports whether Ollama lists the pinned model as loaded.
func (c *Client) loaded(ctx context.Context) bool { return c.residency(ctx).Loaded }

func (c *Client) getJSON(ctx context.Context, path string, limit int64, into any) error {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL(ctx)+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, path)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(into)
}

// netCause is a short operator-readable cause for a failed local call.
func netCause(err error) string {
	var opErr *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer in time"
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return "connection refused"
	}
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

func shortDigest(digest string) string {
	if len(digest) > 19 {
		return digest[:19] + "…"
	}
	return digest
}

func sizeText(bytes int64) string {
	if bytes >= 1_000_000_000 {
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	}
	return fmt.Sprintf("%d MB", bytes/1_000_000)
}

var _ routing.Decider = (*Client)(nil)
