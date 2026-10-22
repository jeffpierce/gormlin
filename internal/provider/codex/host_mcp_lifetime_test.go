package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func lifetimeHost() (*hostDispatch, *seam.HostToolControl) {
	control := &seam.HostToolControl{Definitions: []seam.ToolDefinition{{Name: "probe", Description: "probe", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) { return seam.ToolResult{}, nil }}
	return newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control}, nil, hostTestLogger()), control
}

func lifetimePost(t *testing.T, url, body string) <-chan hostMCPResponse {
	t.Helper()
	done := make(chan hostMCPResponse, 1)
	go func() {
		response, err := http.Post(url, "application/json", strings.NewReader(body))
		if err != nil {
			done <- hostMCPResponse{Error: &hostMCPError{Code: -1, Message: err.Error()}}
			return
		}
		defer response.Body.Close()
		var result hostMCPResponse
		_ = json.NewDecoder(response.Body).Decode(&result)
		done <- result
	}()
	return done
}

func lifetimeReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	case <-time.After(3 * time.Second):
		t.Fatal("MCP lifetime operation did not settle")
		var zero T
		return zero
	}
}

func lifetimeIsError(t *testing.T, response hostMCPResponse) bool {
	t.Helper()
	if response.Error != nil {
		t.Fatalf("MCP transport failed: %#v", response.Error)
	}
	data, _ := json.Marshal(response.Result)
	var result hostMCPToolResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result.IsError
}

func TestThreadMCPEndpointRebindAndCancellation(t *testing.T) {
	a, control := lifetimeHost()
	defer a.close()
	server, err := startHostMCPServer(control, a, hostTestLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.qualifyThread("native-thread"); err != nil {
		t.Fatal(err)
	}
	first := lifetimePost(t, server.url, `{"jsonrpc":"2.0","id":101,"method":"tools/call","params":{"name":"probe","arguments":{},"_meta":{"threadId":"native-thread"}}}`)
	request := lifetimeReceive(t, a.mcpCalls)
	request.reply(&hostMCPToolResult{Content: []hostMCPContent{}}, nil)
	if lifetimeIsError(t, lifetimeReceive(t, first)) {
		t.Fatal("first binding failed")
	}
	a.cancel()
	server.unbind(a)
	idle := lifetimePost(t, server.url, `{"jsonrpc":"2.0","id":102,"method":"tools/call","params":{"name":"probe"}}`)
	if !lifetimeIsError(t, lifetimeReceive(t, idle)) {
		t.Fatal("idle endpoint still supplied operation authority")
	}
	b, _ := lifetimeHost()
	defer b.close()
	if err := server.bind("native-thread", control, b, hostTestLogger()); err != nil {
		t.Fatal(err)
	}
	old := lifetimePost(t, server.url, `{"jsonrpc":"2.0","id":101,"method":"tools/call","params":{"name":"probe","arguments":{}}}`)
	if !lifetimeIsError(t, lifetimeReceive(t, old)) {
		t.Fatal("old request crossed into the successor binding")
	}
	wrong := lifetimePost(t, server.url, `{"jsonrpc":"2.0","id":103,"method":"tools/call","params":{"name":"probe","_meta":{"threadId":"other-thread"}}}`)
	if !lifetimeIsError(t, lifetimeReceive(t, wrong)) {
		t.Fatal("wrong native thread was admitted")
	}
	current := lifetimePost(t, server.url, `{"jsonrpc":"2.0","id":104,"method":"tools/call","params":{"name":"probe","arguments":{}}}`)
	request = lifetimeReceive(t, b.mcpCalls)
	cancelled := lifetimePost(t, server.url, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":104}}`)
	_ = lifetimeReceive(t, cancelled)
	_ = lifetimeReceive(t, request.ctx.Done())
	if !lifetimeIsError(t, lifetimeReceive(t, current)) {
		t.Fatal("explicit MCP cancellation did not settle its original request")
	}
}

type lifetimeDelayedBody struct {
	started chan struct{}
	release chan struct{}
	reader  io.Reader
}

func (b *lifetimeDelayedBody) Read(p []byte) (int, error) {
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	<-b.release
	return b.reader.Read(p)
}
func (*lifetimeDelayedBody) Close() error { return nil }

func TestThreadMCPRequestKeepsBindingCapturedBeforeBodyRead(t *testing.T) {
	a, control := lifetimeHost()
	defer a.close()
	server, err := startHostMCPServer(control, a, hostTestLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.qualifyThread("native-thread")
	body := &lifetimeDelayedBody{started: make(chan struct{}), release: make(chan struct{}),
		reader: strings.NewReader(`{"jsonrpc":"2.0","id":301,"method":"tools/call","params":{"name":"probe","arguments":{}}}`)}
	request := httptest.NewRequest(http.MethodPost, server.url, body)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { server.ServeHTTP(recorder, request); close(done) }()
	_ = lifetimeReceive(t, body.started)
	a.cancel()
	server.unbind(a)
	b, _ := lifetimeHost()
	defer b.close()
	if err := server.bind("native-thread", control, b, hostTestLogger()); err != nil {
		t.Fatal(err)
	}
	close(body.release)
	_ = lifetimeReceive(t, done)
	select {
	case <-b.mcpCalls:
		t.Fatal("a request arriving on the prior binding migrated to its successor")
	default:
	}
	var result hostMCPResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil || !lifetimeIsError(t, result) {
		t.Fatalf("late old request did not fail explicitly: %v", err)
	}
}
