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
}

func (t *observedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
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
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		t.observer.markAuthRequired()
	}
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
