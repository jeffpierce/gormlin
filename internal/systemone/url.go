package systemone

import (
	"context"
	"net"
	"net/url"
	"strings"
)

// baseURL is the Ollama the client asks now: the configured URL (Gormlin's
// one Ollama URL setting, MemoryEmbeddingOllamaURL, captured once so an Admin edit
// applies to the next operation), else the fixed default.
func (c *Client) baseURL(ctx context.Context) string {
	if c.url != nil {
		if configured := strings.TrimRight(strings.TrimSpace(c.url(ctx)), "/"); configured != "" {
			return configured
		}
	}
	return c.base
}

// localURL reports whether base names this machine (localhost or a loopback
// address). The decider never sends message text off the machine.
func localURL(base string) bool {
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
