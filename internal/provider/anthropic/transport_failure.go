package anthropic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// transportNoSend reports why a send failure proves no request reached
// Anthropic: no request headers were written and the error is a DNS lookup,
// connection or TLS handshake failure. Any other transport error stays
// uncertain (the POST may have been delivered) and keeps its existing path.
// The returned kind is a closed code; host is the configured API host.
func transportNoSend(ctx context.Context, err error, trace *sendTrace) (string, bool) {
	if err == nil || trace == nil || trace.wroteHeaders.Load() || ctx.Err() != nil ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", false
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns_lookup_failed", true
	}
	// 10061 is Windows' WSAECONNREFUSED, which syscall.ECONNREFUSED does not match.
	var errno syscall.Errno
	if errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &errno) && errno == 10061 {
		return "connection_refused", true
	}
	var recordHeader tls.RecordHeaderError
	var certificate *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	if errors.As(err, &recordHeader) || errors.As(err, &certificate) || errors.As(err, &authority) || errors.As(err, &hostname) {
		return "tls_handshake_failed", true
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		if op.Timeout() {
			return "connect_timeout", true
		}
		return "connect_failed", true
	}
	return "", false
}

// noSendFailure is the user-visible outcome of a send that provably never left
// this machine: a connectivity problem to fix and resend, not an uncertain
// paid request and not a provider setup problem.
func noSendFailure(kind, baseURL string) seam.TypedError {
	host := "the Anthropic API"
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Hostname() != "" {
		host = parsed.Hostname()
	}
	why := map[string]string{
		"dns_lookup_failed":    "the DNS lookup for " + host + " failed",
		"connection_refused":   "the connection to " + host + " was refused",
		"tls_handshake_failed": "the secure connection to " + host + " could not be established",
		"connect_timeout":      "the connection to " + host + " timed out",
		"connect_failed":       "the connection to " + host + " could not be opened",
	}[kind]
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseTransport,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNotApplicable,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationTransient,
		CauseType: seam.RefusalProviderUnavailable,
		Message:   "Gormlin could not reach Anthropic: " + why + ". Nothing was sent. Check this computer's network connection, then send again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.transport", Type: "transport_error", Reason: kind,
			Message: "no request bytes were written; " + kind}}
}
