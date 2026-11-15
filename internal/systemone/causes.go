package systemone

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
)

// netCause emits only owned categories. net/http's errors can contain complete
// URLs and header operands, including inside url.Error.Err (a malformed Location
// is flattened into a generic error before CheckRedirect runs). Unwrapping the
// outer URL error is therefore NOT redaction. Never return generic Error text.
func netCause(err error) string {
	var dns *net.DNSError
	var op *net.OpError
	var timeout net.Error
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	var tlsRecord tls.RecordHeaderError
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var escape url.EscapeError
	var host url.InvalidHostError
	var protocol *http.ProtocolError
	var status *localHTTPStatus
	switch {
	case errors.Is(err, context.Canceled):
		return "request cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer in time"
	case errors.Is(err, errDestination):
		return "request refused outside the captured local endpoint"
	case errors.Is(err, errRedirectLimit):
		return "Ollama redirected too many times; configure its final local endpoint"
	case errors.Is(err, errLocalResolution):
		return "local hostname could not be resolved; check the configured address"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused; start Ollama or check its local port"
	case errors.As(err, &dns):
		if dns.IsTimeout {
			return "local hostname lookup timed out"
		}
		return "local hostname could not be resolved; check the configured address"
	case errors.As(err, &authority):
		return "TLS certificate authority is not trusted; check Ollama's certificate"
	case errors.As(err, &hostname):
		return "TLS certificate does not match the configured hostname"
	case errors.As(err, &certificate):
		return "TLS certificate is invalid; check its validity and local trust"
	case errors.As(err, &tlsRecord):
		return "TLS handshake failed; check whether the local endpoint uses HTTPS"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "no answer in time"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "Ollama closed the response before it completed"
	case errors.As(err, &syntax), errors.As(err, &shape):
		return "Ollama returned an unreadable JSON response"
	case errors.As(err, &escape), errors.As(err, &host):
		return "request address is invalid; check the local endpoint"
	case errors.As(err, &status):
		return fmt.Sprintf("Ollama returned HTTP %d", status.code)
	case errors.As(err, &protocol):
		return "Ollama returned an invalid HTTP response"
	}
	// Go currently formats malformed Location errors with %v, losing the typed
	// parse error. Recognize ONLY its fixed category prefix; never emit its suffix.
	// Walk wrappers so a second url.Error or an ordinary %w does not hide it.
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if strings.HasPrefix(cause.Error(), "failed to parse Location header ") {
			return "Ollama returned an invalid redirect address; check its local HTTP configuration"
		}
	}
	if errors.As(err, &op) {
		if op.Op == "dial" {
			return "connection could not be established; check Ollama and its local port"
		}
		return "connection to Ollama failed while communicating"
	}
	return "local Ollama request failed; check its address and service"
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

// Status code is owned numeric protocol data, unlike arbitrary HTTP error text.
type localHTTPStatus struct{ code int }

func (e *localHTTPStatus) Error() string { return fmt.Sprintf("Ollama returned HTTP %d", e.code) }
