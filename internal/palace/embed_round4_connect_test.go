package palace

// Re-review finding 3 on 14dc759 (embed round 4): connecting to the embedder
// is bounded by memory_embedding_timeout and Stop alone. The cloned default
// transport kept a 30s dial and a 10s TLS handshake limit of its own.

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"
)

// stalledTLSEndpoint accepts connections and never answers a TLS handshake.
func stalledTLSEndpoint(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	return "https://" + listener.Addr().String()
}

func TestConnectionSetupWaitsForTheConfiguredTimeout(t *testing.T) {
	t.Parallel()
	transport := newEmbeddingTransport()
	if transport.TLSHandshakeTimeout != 0 || embeddingDialer.Timeout != 0 || transport.DialContext == nil {
		t.Fatalf("handshake %v, dial %v; want no timer but the request's", transport.TLSHandshakeTimeout, embeddingDialer.Timeout)
	}
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: stalledTLSEndpoint(t), Model: "fixture:latest", TimeoutSeconds: 11})

	started := time.Now()
	_, _, err = store.generateEmbeddings(context.Background(), []string{"text"})
	elapsed := time.Since(started)
	if cause := typedCause(err); cause != "embedding_timeout" || elapsed < 11*time.Second {
		t.Fatalf("stalled handshake ended after %v with cause %q; want embedding_timeout at the 11s setting", elapsed.Round(time.Millisecond), cause)
	}
	t.Logf("stalled handshake: cause=embedding_timeout after %v (setting 11s, old handshake limit 10s)", elapsed.Round(time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	started = time.Now()
	_, _, err = store.generateEmbeddings(ctx, []string{"text"})
	if cause := typedCause(err); cause != "embedding_cancelled" || time.Since(started) > 5*time.Second {
		t.Fatalf("Stop during the handshake: cause %q after %v; want embedding_cancelled at once", cause, time.Since(started))
	}
}
