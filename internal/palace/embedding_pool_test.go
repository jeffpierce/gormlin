package palace

// gormlin_bugs:577: the Store keeps one keep-alive pool to its embedder
// instead of a new TCP connection (and a TIME_WAIT socket) per request.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type poolFixture struct {
	server         *httptest.Server
	opened, closed atomic.Int32
}

func newPoolFixture(t *testing.T) *poolFixture {
	f := &poolFixture{}
	f.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"fixture:latest","embeddings":[[1,0]]}`))
	}))
	f.server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			f.opened.Add(1)
		case http.StateClosed:
			f.closed.Add(1)
		}
	}
	f.server.Start()
	t.Cleanup(f.server.Close)
	return f
}

func poolStore(t *testing.T, logs *bytes.Buffer, url string) *Store {
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: url, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})
	return store
}

func embedOK(t *testing.T, store *Store, input string) {
	t.Helper()
	if _, _, err := store.generateEmbeddings(context.Background(), []string{input}); err != nil {
		t.Fatalf("%s: %v", input, err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEmbeddingPoolReusesOneConnectionAndClosesOnStoreClose(t *testing.T) {
	fixture := newPoolFixture(t)
	var logs bytes.Buffer
	baseline := runtime.NumGoroutine()
	store := poolStore(t, &logs, fixture.server.URL)
	for i := 0; i < 5; i++ {
		embedOK(t, store, fmt.Sprintf("input %d", i))
	}
	if opened := fixture.opened.Load(); opened != 1 {
		t.Fatalf("5 sequential embeddings opened %d connections, want 1 pooled connection", opened)
	}
	if got := strings.Count(logs.String(), "conn_reused=true"); got != 4 {
		t.Fatalf("conn_reused=true on %d receipts, want 4:\n%s", got, logs.String())
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pooled connection to close", func() bool { return fixture.closed.Load() == 1 })
	waitFor(t, "the pool's goroutines to end", func() bool { return runtime.NumGoroutine() <= baseline })
	if !strings.Contains(logs.String(), "palace embedding pool closed") || !strings.Contains(logs.String(), "reason=store_closed") {
		t.Fatalf("Close left no pool-closed DEBUG line:\n%s", logs.String())
	}
}

func TestEmbeddingPoolRebuildsOnEndpointChange(t *testing.T) {
	a, b := newPoolFixture(t), newPoolFixture(t)
	var logs bytes.Buffer
	store := poolStore(t, &logs, a.server.URL)
	defer store.Close()
	embedOK(t, store, "to a")
	embedOK(t, store, "to a again")
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 2, OllamaURL: b.server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})
	embedOK(t, store, "to b")
	embedOK(t, store, "to b again")
	if a.opened.Load() != 1 || b.opened.Load() != 1 {
		t.Fatalf("connections opened: a=%d b=%d, want one each", a.opened.Load(), b.opened.Load())
	}
	waitFor(t, "the old endpoint's connection to close", func() bool { return a.closed.Load() == 1 })
	if !strings.Contains(logs.String(), "reason=endpoint_changed") {
		t.Fatalf("no endpoint_changed DEBUG line:\n%s", logs.String())
	}
}

// resetOnReuseEmbedder answers the first request on each connection and
// resets the connection when a second request arrives on it: an embedder
// that restarted under a pooled keep-alive connection.
func resetOnReuseEmbedder(t *testing.T, posts *atomic.Int32) string {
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
			go func(c net.Conn) {
				defer c.Close()
				reader := bufio.NewReader(c)
				for served := 0; ; served++ {
					req, err := http.ReadRequest(reader)
					if err != nil {
						return
					}
					_, _ = reader.Discard(int(req.ContentLength))
					posts.Add(1)
					if served == 1 {
						_ = c.(*net.TCPConn).SetLinger(0)
						return
					}
					body := `{"model":"fixture:latest","embeddings":[[1,0]]}`
					_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
				}
			}(conn)
		}
	}()
	return "http://" + listener.Addr().String()
}

func TestEmbeddingRetriesOnceOnAFreshConnectionAfterAReusedConnectionReset(t *testing.T) {
	var posts atomic.Int32
	var logs bytes.Buffer
	store := poolStore(t, &logs, resetOnReuseEmbedder(t, &posts))
	defer store.Close()
	embedOK(t, store, "first")
	embedOK(t, store, "second, on the reused connection the embedder resets")
	if got := posts.Load(); got != 3 {
		t.Fatalf("embedder saw %d POSTs, want 3 (first, reset, one retry)", got)
	}
	out := logs.String()
	for _, want := range []string{"retried_on_fresh_conn=true", "palace embedding retry on fresh connection", "retry_cause=conn_"} {
		if !strings.Contains(out, want) {
			t.Fatalf("logs lack %q:\n%s", want, out)
		}
	}
}
