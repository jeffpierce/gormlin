package readhttp

import (
	"crypto/tls"
	"errors"
	"net"
	"os"
	"strconv"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Winsock codes Go's syscall constants for other platforms do not equal.
const (
	wsaConnRefused syscall.Errno = 10061
	wsaConnReset   syscall.Errno = 10054
	wsaNetUnreach  syscall.Errno = 10051
	wsaHostUnreach syscall.Errno = 10065
)

// transportCause names a GET that failed on the connection with typed facts
// read from the error itself (the *net.OpError's op and network, the errno,
// a DNS or TLS failure), not from its wording, which differs between Unix and
// Windows. The request URL is never copied in: it can carry a query.
func transportCause(route string, sendErr error) seam.Cause {
	kind := transportKind(sendErr)
	c := seam.Cause{Source: "provider.http", Type: "transport_" + kind, Phase: seam.PhaseTransport,
		Retryability: seam.RetrySafeAfterBackoff, Detail: "The GET to " + route + " failed on the connection (" + kind + ")."}
	var op *net.OpError
	if errors.As(sendErr, &op) {
		c.Chain = append(c.Chain, "op="+op.Op, "net="+op.Net)
	}
	var errno syscall.Errno
	if errors.As(sendErr, &errno) {
		c.Chain = append(c.Chain, "errno="+strconv.FormatUint(uint64(errno), 10))
	}
	var sys *os.SyscallError
	if errors.As(sendErr, &sys) {
		c.Chain = append(c.Chain, "syscall="+sys.Syscall, sys.Err.Error())
	}
	return c
}

func transportKind(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		if dns.IsNotFound {
			return "dns_not_found"
		}
		return "dns_failed"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.ECONNREFUSED, wsaConnRefused:
			return "connection_refused"
		case syscall.ECONNRESET, wsaConnReset:
			return "connection_reset"
		case syscall.ENETUNREACH, syscall.EHOSTUNREACH, wsaNetUnreach, wsaHostUnreach:
			return "network_unreachable"
		}
	}
	var record tls.RecordHeaderError
	var cert *tls.CertificateVerificationError
	if errors.As(err, &record) || errors.As(err, &cert) {
		return "tls_failed"
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return "timeout"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return "connect_failed"
	}
	return "send_failed"
}
