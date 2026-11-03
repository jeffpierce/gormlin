package sso

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Origin is a canonical scheme://host[:port]: https, or http only for
// 127.0.0.1 and localhost; lower-case host; no default port, path, query,
// fragment or user info. The zero Origin is "no origin"; every other value was
// produced by ParseOrigin, so an Origin never holds an invalid value.
type Origin struct{ value string }

func (o Origin) String() string { return o.value }

// IsZero reports the zero Origin.
func (o Origin) IsZero() bool { return o.value == "" }

// ParseOrigin validates raw as an origin and returns its canonical form. The
// error names the exact cause so Admin can show it.
func ParseOrigin(raw string) (Origin, error) {
	if raw == "" {
		return Origin{}, fmt.Errorf("origin is empty")
	}
	if strings.TrimSpace(raw) != raw || strings.ContainsFunc(raw, isControlOrSpace) {
		return Origin{}, fmt.Errorf("origin %q contains spaces or control characters", raw)
	}
	if strings.Contains(raw, "*") {
		return Origin{}, fmt.Errorf("origin %q: wildcards are not supported; list each origin", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Origin{}, fmt.Errorf("origin %q is not a URL: %v", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return Origin{}, fmt.Errorf("origin %q must start with https://", raw)
	}
	if u.Opaque != "" || u.Host == "" {
		return Origin{}, fmt.Errorf("origin %q must be scheme://host[:port]", raw)
	}
	if u.User != nil {
		return Origin{}, fmt.Errorf("origin %q must not contain user info", raw)
	}
	if u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw[len(u.Scheme)+3:], "/?#") {
		return Origin{}, fmt.Errorf("origin %q must have no path, query or fragment; write it as %s://%s", raw, scheme, strings.ToLower(u.Host))
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.HasPrefix(u.Host, "[") {
		return Origin{}, fmt.Errorf("origin %q: IPv6 literals are not supported", raw)
	}
	if err := validHost(host); err != nil {
		return Origin{}, fmt.Errorf("origin %q: %v", raw, err)
	}
	if strings.HasSuffix(u.Host, ":") {
		return Origin{}, fmt.Errorf("origin %q has an empty port", raw)
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return Origin{}, fmt.Errorf("origin %q: port %q is not 1-65535", raw, port)
		}
		if scheme == "https" && n == 443 || scheme == "http" && n == 80 {
			port = ""
		}
	}
	if scheme == "http" && !isLoopbackHost(host) {
		return Origin{}, fmt.Errorf("origin %q: http is allowed only for 127.0.0.1 and localhost; use https", raw)
	}
	value := scheme + "://" + host
	if port != "" {
		value += ":" + port
	}
	return Origin{value: value}, nil
}

// OriginOf returns the origin of an absolute http(s) URL, such as a discovery
// endpoint, with the same rules as ParseOrigin.
func OriginOf(rawURL string) (Origin, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return Origin{}, fmt.Errorf("%q is not an absolute URL", rawURL)
	}
	return ParseOrigin(u.Scheme + "://" + u.Host)
}

func isLoopbackHost(host string) bool { return host == "127.0.0.1" || host == "localhost" }

// validHost accepts an IPv4 literal or an ASCII DNS name. Internationalized
// names must be written in their xn-- form, which is what the browser reports.
func validHost(host string) error {
	if host == "" {
		return fmt.Errorf("host is empty")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			return fmt.Errorf("IPv6 literals are not supported")
		}
		return nil
	}
	if len(host) > 253 {
		return fmt.Errorf("host is longer than 253 characters")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("host %q has an empty or over-long label", host)
		}
		for i, r := range label {
			alnum := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
			if r > 0x7f {
				return fmt.Errorf("host %q is not ASCII; use its xn-- (punycode) form", host)
			}
			if !alnum && (r != '-' || i == 0 || i == len(label)-1) {
				return fmt.Errorf("host %q has an invalid character %q", host, r)
			}
		}
	}
	return nil
}

func isControlOrSpace(r rune) bool { return r <= 0x20 || r == 0x7f }
