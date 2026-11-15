package systemone

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// This models net/http/client.go's flattened malformed-Location error exactly:
// %v consumes the typed URL parse error before CheckRedirect can inspect it.
// No network, profile, or model is required by these regression operands.
func TestNetCauseNeverExposesMalformedLocationOperand(t *testing.T) {
	for _, location := range []string{"/private?token=secret%zz", "/private%zz?token=secret"} {
		inner := fmt.Errorf("failed to parse Location header %q: %v", location, errors.New("invalid URL escape"))
		wrapped := &url.Error{Op: "Post", URL: "http://user:password@localhost/private?token=secret", Err: inner}
		cases := []error{inner, wrapped, fmt.Errorf("outer secret: %w", &url.Error{Op: "Get", URL: location, Err: wrapped})}
		for _, err := range cases {
			got := netCause(err)
			if got != "Ollama returned an invalid redirect address; check its local HTTP configuration" {
				t.Fatalf("unexpected safe category: %q", got)
			}
			assertNoURLOperands(t, got)
			failure := requestFailure(context.Background(), context.Background(), asked{id: "work", err: err}, routing.Verdict{})
			if failure == nil || failure.Cause != routing.DeciderRequestFailed {
				t.Fatal("missing typed decision failure")
			}
			assertNoURLOperands(t, failure.Message)
		}
	}
}

func TestNetCauseKeepsSafeOrdinaryFailureCategories(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.Canceled, "request cancelled"},
		{context.DeadlineExceeded, "no answer in time"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "connection refused; start Ollama or check its local port"},
		{&net.OpError{Op: "dial", Err: errors.New("private secret")}, "connection could not be established; check Ollama and its local port"},
		{&net.DNSError{Name: "private?token=secret", Err: "private secret"}, "local hostname could not be resolved; check the configured address"},
		{&net.DNSError{Name: "private", IsTimeout: true}, "local hostname lookup timed out"},
		{x509.HostnameError{Host: "private?token=secret"}, "TLS certificate does not match the configured hostname"},
		{io.ErrUnexpectedEOF, "Ollama closed the response before it completed"},
		{&json.UnmarshalTypeError{Value: "private secret"}, "Ollama returned an unreadable JSON response"},
		{url.EscapeError("%zz private secret"), "request address is invalid; check the local endpoint"},
		{&localHTTPStatus{code: 403}, "Ollama returned HTTP 403"},
		{errDestination, "request refused outside the captured local endpoint"},
		{errRedirectLimit, "Ollama redirected too many times; configure its final local endpoint"},
		{errLocalResolution, "local hostname could not be resolved; check the configured address"},
		{errors.New("header Location: /private?token=secret%zz"), "local Ollama request failed; check its address and service"},
	}
	for _, tc := range cases {
		// Ordinary %w and nested URL wrappers must neither hide categories nor expose
		// their URL, operation string, error message, certificate host or DNS name.
		wrapped := fmt.Errorf("private secret: %w", &url.Error{Op: "private", URL: "/private?token=secret", Err: tc.err})
		got := netCause(wrapped)
		if got != tc.want {
			t.Errorf("category = %q, want %q", got, tc.want)
		}
		assertNoURLOperands(t, got)
	}
}

func assertNoURLOperands(t *testing.T, text string) {
	t.Helper()
	for _, token := range []string{"private", "token=", "secret", "%zz", "password", "http://"} {
		if strings.Contains(text, token) {
			t.Fatalf("URL/header operand leaked into output: %q", text)
		}
	}
}
