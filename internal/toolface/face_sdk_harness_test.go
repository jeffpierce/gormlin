package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// syncBuffer is a log sink that tolerates the SDK's own goroutines writing
// while a test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(b, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// records returns every JSON record with this message.
func (b *syncBuffer) records(msg string) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == msg {
			out = append(out, record)
		}
	}
	return out
}

// waitRecord waits until a record with this message and these fields exists.
func (b *syncBuffer) waitRecord(t *testing.T, msg string, fields map[string]any) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, record := range b.records(msg) {
			matched := true
			for key, want := range fields {
				if fmt.Sprint(record[key]) != fmt.Sprint(want) {
					matched = false
				}
			}
			if matched {
				return record
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q record with %v in:\n%s", msg, fields, b.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// exchange is one HTTP response as the client received it.
type exchange struct {
	method, mcpMethod string
	status            int
	header            http.Header
	body              []byte
}

// recorder is an http.RoundTripper that keeps every response's status, headers
// and (for application/json) body, so a test reads the raw wire an SDK client saw.
type recorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	seen []exchange
}

func newRecorder() *recorder {
	return &recorder{base: &http.Transport{DisableKeepAlives: true, Proxy: nil}}
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	seen := exchange{method: req.Method, mcpMethod: req.Header.Get("Mcp-Method"), status: resp.StatusCode, header: resp.Header.Clone()}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		if readErr != nil {
			return nil, readErr
		}
		seen.body = body
	}
	r.mu.Lock()
	r.seen = append(r.seen, seen)
	r.mu.Unlock()
	return resp, nil
}

func (r *recorder) exchanges() []exchange {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]exchange(nil), r.seen...)
}

// startFace binds s on an ephemeral loopback port and stops it at cleanup.
func startFace(t *testing.T, s *Server) Listening {
	t.Helper()
	listening, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(listening.Stop)
	return listening
}

// connect opens an SDK client session against address: the current revision
// when version is "", otherwise pinned to version.
func connect(t *testing.T, address, version string, options *mcp.ClientOptions, rec *recorder) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "face-probe", Version: "1.0"}, options)
	transport := &mcp.StreamableClientTransport{Endpoint: "http://" + address, HTTPClient: &http.Client{Transport: rec}, MaxRetries: -1}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatalf("connect at %q: %v", version, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// rawPost sends one body with the headers given and returns status, headers and body.
func rawPost(t *testing.T, address, body string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+address+"/", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", defaultAccept)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}, Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

// currentHeaders and currentMeta make a raw request a 2026-07-28 one.
func currentHeaders(method, name string) map[string]string {
	headers := map[string]string{"Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": method}
	if name != "" {
		headers["Mcp-Name"] = name
	}
	return headers
}

const currentMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"raw-probe","version":"0.1"}}`
