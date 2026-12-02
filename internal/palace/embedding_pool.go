package palace

import (
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// The Store keeps one keep-alive transport to its configured embedder
// (gormlin_bugs:577). Until 61309bc1d every request built its own transport
// and closed it afterwards, so each embedding opened a new TCP connection and
// left one TIME_WAIT socket behind; a burst piled up thousands and made Ollama
// refuse requests. The pooled transport is still built by
// newEmbeddingTransport: no proxy, no dial or handshake timer, the request
// context is the only bound.
const (
	// embeddingPoolMaxIdlePerHost covers the Store gate's two concurrent
	// requests with room for the auto-embed retry and recall to overlap.
	embeddingPoolMaxIdlePerHost = 4
	// embeddingPoolIdleTimeout closes a connection nobody used for a minute,
	// well inside Ollama's own idle limit.
	embeddingPoolIdleTimeout = 60 * time.Second
)

// embeddingPool holds the Store's one shared transport. Its zero value is
// ready; the transport is built on first use.
type embeddingPool struct {
	mu        sync.Mutex
	origin    string
	revision  uint64
	transport *http.Transport
	client    *http.Client
	closed    bool
}

func newPooledEmbeddingTransport() *http.Transport {
	transport := newEmbeddingTransport()
	transport.MaxIdleConns = embeddingPoolMaxIdlePerHost
	transport.MaxIdleConnsPerHost = embeddingPoolMaxIdlePerHost
	transport.IdleConnTimeout = embeddingPoolIdleTimeout
	return transport
}

func embeddingClient(transport *http.Transport) *http.Client {
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func embeddingOrigin(base *url.URL) string { return base.Scheme + "://" + base.Host }

// lease returns the client for one request to base and the release to run
// once the request's body is closed. The pool follows the newest configured
// endpoint: a newer revision naming another origin closes the old pool and
// builds a new one. A request carrying an older revision for another origin
// (an index run captured before the endpoint changed) gets a one-shot
// transport, so a captured run and live requests never rebuild the pool back
// and forth. After Close every request is one-shot, as before the pool.
func (p *embeddingPool) lease(log *slog.Logger, base *url.URL, revision uint64) (*http.Client, func()) {
	if log == nil {
		log = slog.Default()
	}
	origin := embeddingOrigin(base)
	p.mu.Lock()
	defer p.mu.Unlock()
	oneShot := ""
	switch {
	case p.closed:
		oneShot = "store_closed"
	case p.transport != nil && p.origin == origin:
		if revision > p.revision {
			log.Debug("palace embedding pool kept", "module", "palace", "reason", "revision_advanced_same_endpoint",
				"origin", origin, "previous_config_revision", p.revision, "config_revision", revision)
			p.revision = revision
		}
		return p.client, p.release(p.transport)
	case p.transport != nil && revision < p.revision:
		oneShot = "older_revision_other_endpoint"
	}
	if oneShot != "" {
		transport := newEmbeddingTransport()
		log.Debug("palace embedding one-shot transport", "module", "palace", "reason", oneShot,
			"origin", origin, "config_revision", revision, "pool_origin", p.origin, "pool_config_revision", p.revision)
		return embeddingClient(transport), transport.CloseIdleConnections
	}
	reason := "first_use"
	if p.transport != nil {
		reason = "endpoint_changed"
		p.transport.CloseIdleConnections()
		log.Debug("palace embedding pool closed", "module", "palace", "reason", reason,
			"origin", p.origin, "config_revision", p.revision, "next_origin", origin, "next_config_revision", revision)
	}
	p.origin, p.revision = origin, revision
	p.transport = newPooledEmbeddingTransport()
	p.client = embeddingClient(p.transport)
	log.Debug("palace embedding pool built", "module", "palace", "reason", reason, "origin", origin, "config_revision", revision,
		"max_idle_per_host", embeddingPoolMaxIdlePerHost, "idle_timeout_ms", embeddingPoolIdleTimeout.Milliseconds())
	return p.client, p.release(p.transport)
}

// release closes the idle connections of a transport that was retired
// (endpoint change or Close) while its request was in flight, so no
// connection outlives the pool it came from.
func (p *embeddingPool) release(transport *http.Transport) func() {
	return func() {
		p.mu.Lock()
		retired := p.closed || p.transport != transport
		p.mu.Unlock()
		if retired {
			transport.CloseIdleConnections()
		}
	}
}

// close retires the pool for good; Store.Close calls it once.
func (p *embeddingPool) close(log *slog.Logger) {
	p.mu.Lock()
	transport, origin, revision := p.transport, p.origin, p.revision
	p.closed, p.transport, p.client = true, nil, nil
	p.mu.Unlock()
	if transport != nil {
		transport.CloseIdleConnections()
	}
	if log == nil {
		log = slog.Default()
	}
	log.Debug("palace embedding pool closed", "module", "palace", "reason", "store_closed",
		"origin", origin, "config_revision", revision, "was_built", transport != nil)
}
