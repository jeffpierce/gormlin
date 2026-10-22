package ollama

import (
	"errors"
	"net"
	"syscall"
)

// Windows reports connection failures with Winsock codes that Go's syscall
// constants for other platforms do not equal.
const (
	wsaConnRefused syscall.Errno = 10061
	wsaNetUnreach  syscall.Errno = 10051
	wsaHostUnreach syscall.Errno = 10065
)

// dialFailureKind classifies a client.Do failure that happened before any
// request byte could be written: the TCP connection (or its DNS lookup) never
// completed. Every other failure returns "" because it may have reached Ollama.
func dialFailureKind(err error) string {
	if err == nil {
		return ""
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		switch {
		case dns.IsNotFound:
			return "dns_not_found"
		case dns.IsTimeout:
			return "dns_timeout"
		}
		return "dns_failed"
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return ""
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.ECONNREFUSED, wsaConnRefused:
			return "connection_refused"
		case syscall.ENETUNREACH, syscall.EHOSTUNREACH, wsaNetUnreach, wsaHostUnreach:
			return "network_unreachable"
		}
	}
	if op.Timeout() {
		return "connect_timeout"
	}
	return "connect_failed"
}

// dialKindPhrase is the operator wording for a dial-phase kind.
func dialKindPhrase(kind string) string {
	switch kind {
	case "connection_refused":
		return "the connection was refused"
	case "network_unreachable":
		return "there is no network route to it"
	case "connect_timeout":
		return "the connection timed out"
	case "dns_not_found":
		return "its address could not be found"
	case "dns_timeout", "dns_failed":
		return "its address lookup failed"
	}
	return "the connection could not be opened"
}
