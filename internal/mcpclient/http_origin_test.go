package mcpclient

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type originRoundTripFunc func(*http.Request) (*http.Response, error)

func (f originRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func originClient(t *testing.T, kind seam.MCPTransport) *http.Client {
	t.Helper()
	t.Setenv("GORMLIN_SYNTHETIC_MCP_TOKEN", "synthetic-token")
	cfg := seam.MCPServerConfig{Name: "synthetic", Transport: kind, URL: "https://one.invalid/mcp",
		BearerTokenEnvironment: "GORMLIN_SYNTHETIC_MCP_TOKEN",
		HeaderEnvironment:      map[string]string{"X-Private-Key": "GORMLIN_SYNTHETIC_MCP_TOKEN"}}
	tr, _, _, closeFn, err := makeTransport(context.Background(), cfg, newRawObserver(), "synthetic", 1, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeFn)
	switch tr := tr.(type) {
	case *mcp.SSEClientTransport:
		return tr.HTTPClient
	case *mcp.StreamableClientTransport:
		return tr.HTTPClient
	default:
		t.Fatalf("unexpected transport %T", tr)
		return nil
	}
}

func TestHTTPOriginRedirects(t *testing.T) {
	for _, kind := range []seam.MCPTransport{seam.MCPTransportSSE, seam.MCPTransportStreamableHTTP} {
		for _, code := range []int{301, 302, 303, 307, 308} {
			for _, target := range []string{"https://two.invalid/steal", "http://one.invalid/steal", "https://one.invalid:444/steal", "https://ONE.invalid:443/next"} {
				t.Run(string(kind)+http.StatusText(code)+target, func(t *testing.T) {
					client := originClient(t, kind)
					calls := 0
					client.Transport.(*observedRoundTripper).base = originRoundTripFunc(func(r *http.Request) (*http.Response, error) {
						calls++
						if r.Header.Get("Authorization") != "Bearer synthetic-token" || r.Header.Get("X-Private-Key") != "synthetic-token" {
							t.Fatal("configured credentials missing on authorized origin")
						}
						if r.Body != nil {
							_ = r.Body.Close()
						}
						resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}
						if calls == 1 {
							resp.StatusCode = code
							resp.Header.Set("Location", target)
						}
						return resp, nil
					})
					r, _ := http.NewRequest(http.MethodPost, "https://one.invalid/mcp", strings.NewReader("synthetic body"))
					resp, err := client.Do(r)
					if resp != nil {
						_ = resp.Body.Close()
					}
					allowed := strings.Contains(target, "ONE.invalid:443")
					if allowed && (err != nil || calls != 2) {
						t.Fatalf("same origin: calls=%d err=%v", calls, err)
					}
					if !allowed && (!originRefused(err) || calls != 1 || safeCause(err) != originRefusedCause) {
						t.Fatalf("alternate origin: calls=%d err=%v", calls, err)
					}
				})
			}
		}
	}
}

type originUnreadBody struct{ read, closed bool }

func (b *originUnreadBody) Read([]byte) (int, error) { b.read = true; return 0, io.EOF }
func (b *originUnreadBody) Close() error             { b.closed = true; return nil }

func TestHTTPOriginDirectRequestsAndRedirectLimit(t *testing.T) {
	for _, kind := range []seam.MCPTransport{seam.MCPTransportSSE, seam.MCPTransportStreamableHTTP} {
		client := originClient(t, kind)
		tr := client.Transport.(*observedRoundTripper)
		tr.base = originRoundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("alternate origin reached base transport")
			return nil, nil
		})
		// Models advertised SSE POST endpoints and repeated SDK requests, without
		// relying on CheckRedirect or Go's sensitive-header stripping at all.
		for i := 0; i < 2; i++ {
			for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
				body := &originUnreadBody{}
				r, _ := http.NewRequest(method, "https://two.invalid/messages?session=synthetic", body)
				_, err := tr.RoundTrip(r)
				if !originRefused(err) || body.read || !body.closed {
					t.Fatalf("body read=%v closed=%v err=%v", body.read, body.closed, err)
				}
			}
		}
		u, _ := url.Parse("https://one.invalid/next")
		if err := client.CheckRedirect(&http.Request{URL: u}, make([]*http.Request, 10)); err == nil {
			t.Fatal("default redirect limit lost")
		}
	}
}
