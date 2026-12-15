package providerhost

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A loopback /api/tags body that breaks off mid-read is an unavailable daemon,
// never an invalid inventory.
func TestListOllamaModelsBrokenTagsBodyIsProviderUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, `{"models":[{"name":"test:latest"`)
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer server.Close()
	_, err := listOllamaModels(context.Background(), server.URL, "", false)
	var listing *sourceModelsListingError
	if !errors.As(err, &listing) || listing.cause != seam.SourceModelsCauseProviderUnavailable {
		t.Fatalf("broken tags body: %v", err)
	}
}
