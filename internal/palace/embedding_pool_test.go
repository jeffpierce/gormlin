package palace

// gormlin_bugs:577: the Store keeps one keep-alive pool to its embedder
// instead of a new TCP connection (and a TIME_WAIT socket) per request.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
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
	closeOnCleanup(t, store)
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

// countingEmbedder is a raw HTTP/1.1 embedder that reads each request's whole
// body before counting it, so a resent POST shows up as a second count.
// onServed runs after each request is counted, with how many this connection
// served before it; returning false drops the connection with a reset instead
// of answering.
func countingEmbedder(t *testing.T, posts *atomic.Int32, onServed func(c net.Conn, served int) bool) string {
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
					if _, err := io.ReadFull(reader, make([]byte, req.ContentLength)); err != nil {
						return
					}
					posts.Add(1)
					if !onServed(c, served) {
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

// An embedder that read the whole POST and then reset the reused connection
// may already have computed it: the request fails with its typed cause and is
// not sent again (the reviewer's double-send, ed91c4033).
func TestEmbeddingIsNotResentAfterAReusedConnectionResetsPastTheWrite(t *testing.T) {
	var posts atomic.Int32
	var logs bytes.Buffer
	store := poolStore(t, &logs, countingEmbedder(t, &posts, func(_ net.Conn, served int) bool { return served != 1 }))
	defer store.Close()
	embedOK(t, store, "first")
	_, _, err := store.generateEmbeddings(context.Background(), []string{"second, read in full then reset"})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "embedding_transport" {
		t.Fatalf("error = %#v, want typed embedding_transport failure", err)
	}
	if got := posts.Load(); got != 2 {
		t.Fatalf("embedder counted %d full POST bodies, want 2 (the second exactly once)", got)
	}
	if !strings.Contains(logs.String(), "conn_reused=true conn_attempts=1") {
		t.Fatalf("failed receipt does not show one attempt on a reused connection:\n%s", logs.String())
	}
	embedOK(t, store, "third, on a fresh connection")
	if got := posts.Load(); got != 3 {
		t.Fatalf("embedder counted %d POSTs after recovery, want 3", got)
	}
}

// An embedder that closed the idle pooled connection before the next request
// was written (a restart between requests) costs nothing: net/http drops the
// dead connection or resends the unwritten request, and the POST is counted
// once.
func TestEmbeddingSucceedsAfterTheEmbedderClosedAnIdlePooledConnection(t *testing.T) {
	var posts atomic.Int32
	var logs bytes.Buffer
	closed := make(chan struct{})
	var first sync.Once
	url := countingEmbedder(t, &posts, func(c net.Conn, served int) bool {
		if served == 0 { // only the first connection closes while idle
			first.Do(func() { go func() { time.Sleep(20 * time.Millisecond); _ = c.Close(); close(closed) }() })
		}
		return true
	})
	store := poolStore(t, &logs, url)
	defer store.Close()
	embedOK(t, store, "first")
	<-closed
	time.Sleep(100 * time.Millisecond)
	embedOK(t, store, "second, after the idle connection closed")
	if got := posts.Load(); got != 2 {
		t.Fatalf("embedder counted %d POSTs, want 2", got)
	}
	last := ""
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "palace embedding request") {
			last = line
		}
	}
	if !strings.Contains(last, "conn_reused=false") && !strings.Contains(last, "conn_attempts=2") {
		t.Fatalf("second receipt neither dialed anew nor shows net/http's resend:\n%s", last)
	}
	t.Logf("second receipt: %s", last)
}
