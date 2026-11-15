package mcpclient

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type observedRoundTripper struct {
	base     http.RoundTripper
	observer *rawObserver
	config   seam.MCPServerConfig
	boundary *httpOriginBoundary
}

func (t *observedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	// Check before resolving credentials, observing the body, or dialing. SSE
	// advertised endpoints and SDK retries need this check even without redirects.
	if err := t.boundary.check(request); err != nil {
		if request.Body != nil {
			_ = request.Body.Close()
		}
		return nil, err
	}
	copyRequest := request.Clone(request.Context())
	copyRequest.Header = request.Header.Clone()
	for name, values := range resolveHeaders(t.config) {
		for _, value := range values {
			copyRequest.Header.Set(name, value)
		}
	}
	if request.Body != nil {
		prefix, err := io.ReadAll(io.LimitReader(request.Body, maxObservedFrame+1))
		if err != nil {
			_ = request.Body.Close()
			return nil, err
		}
		if len(prefix) <= maxObservedFrame {
			t.observer.outbound(prefix)
		}
		copyRequest.Body = &replayedBody{Reader: io.MultiReader(bytes.NewReader(prefix), request.Body), original: request.Body}
	}
	response, err := t.base.RoundTrip(copyRequest)
	if err != nil {
		return nil, err
	}
	t.observer.observeHTTP(request.Context(), response.StatusCode)
	if response.Body != nil {
		response.Body = &observedBody{ReadCloser: response.Body, observer: t.observer, eventStream: strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream")}
	}
	return response, nil
}

type replayedBody struct {
	io.Reader
	original io.ReadCloser
}

func (b *replayedBody) Close() error { return b.original.Close() }
