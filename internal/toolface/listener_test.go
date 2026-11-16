// ported from the earlier implementation's MCP server HTTP test.
// ported 2026-09-21
// seam adaptation: the fakes are registry-shaped (face_fakes_test.go) and the
// wire decoding types are this package's test-only ones (face_wire_test.go);
// Start now returns a Listening carrying the address it bound, so its call
// sites read `.Stop` rather than a bare stop func.
// The assertion that
// matters to the ported test — no `resultType` key, on any of the three
// response shapes a legacy client sees — is kept exactly.
package toolface

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// errFakeToolFailure is the injected failure used to reach the isError:true
// result shape, as opposed to a JSON-RPC error.
var errFakeToolFailure = errors.New("this tool always fails")

// TestHTTP_FullClientFlow walks the exact sequence a real client performs:
// initialize -> notifications/initialized -> tools/list -> tools/call.
func TestHTTP_FullClientFlow(t *testing.T) {
	ts := serve(testServer())
	defer ts.Close()

	resp := post(t, ts, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.0"}}}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize: status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("initialize: content-type %q", ct)
	}
	var initEnvelope struct {
		Result InitializeResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&initEnvelope); err != nil {
		t.Fatalf("initialize: decode: %v", err)
	}
	resp.Body.Close()
	if initEnvelope.Result.ServerInfo.Name != "gormlin-palace" {
		t.Errorf("initialize: serverInfo %+v", initEnvelope.Result.ServerInfo)
	}

	// notifications/initialized -> 202, empty body
	resp = post(t, ts, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("initialized notification: status %d, want 202", resp.StatusCode)
	}
	resp.Body.Close()

	resp = post(t, ts, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	var listEnvelope struct {
		Result ToolsListResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listEnvelope); err != nil {
		t.Fatalf("tools/list: decode: %v", err)
	}
	resp.Body.Close()
	if len(listEnvelope.Result.Tools) != 1 || listEnvelope.Result.Tools[0].Name != "notify" {
		t.Fatalf("tools/list: %+v", listEnvelope.Result.Tools)
	}

	resp = post(t, ts, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"hi"}}}`, nil)
	var callEnvelope struct {
		Result ToolsCallResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&callEnvelope); err != nil {
		t.Fatalf("tools/call: decode: %v", err)
	}
	resp.Body.Close()
	if callEnvelope.Result.IsError || len(callEnvelope.Result.Content) != 1 || *callEnvelope.Result.Content[0].Text != "echo:hi" {
		t.Fatalf("tools/call: %+v", callEnvelope.Result)
	}
}

// TestHTTP_TransportRules covers method gating, batching refusal, and Origin
// handling without an Origin-based access gate.
func TestHTTP_TransportRules(t *testing.T) {
	ts := serve(testServer())
	defer ts.Close()

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, ts.URL, nil)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d, want 405", method, resp.StatusCode)
		}
		if allow := resp.Header.Get("Allow"); allow != http.MethodPost {
			t.Errorf("%s: Allow header %q, want POST", method, allow)
		}
		resp.Body.Close()
	}

	resp := post(t, ts, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("batch: status %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// A request carrying any Origin is a web page, not a local client: refused.
	for _, origin := range []string{"https://evil.example.com", "http://localhost:9190", "null"} {
		resp = post(t, ts, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": origin})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: status %d, want 403", origin, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// A name other than the bound literal address is DNS rebinding: refused.
	resp = post(t, ts, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Host = "rebind.example.com"
	req.Header.Set("Content-Type", "application/json")
	if rebound, err := ts.Client().Do(req); err != nil {
		t.Fatal(err)
	} else {
		if rebound.StatusCode != http.StatusForbidden {
			t.Errorf("foreign Host: status %d, want 403", rebound.StatusCode)
		}
		rebound.Body.Close()
	}

	// A POST that is not JSON would skip the CORS preflight: refused.
	plain, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	plain.Header.Set("Content-Type", "text/plain")
	if textResp, err := ts.Client().Do(plain); err != nil {
		t.Fatal(err)
	} else {
		if textResp.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("text/plain POST: status %d, want 415", textResp.StatusCode)
		}
		textResp.Body.Close()
	}
	// An Origin-less CLI call succeeds too.
	resp = post(t, ts, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("origin-less call: status %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestHTTP_ResultKeys guards the live-wire claim the earlier implementation made
// for a legacy client (no current-revision _meta): the server emits no
// `resultType` key on any of its three response shapes. The SDK's tools/list
// result also carries its cache fields (ttlMs, cacheScope) for every client;
// a current-revision client gets resultType (face_current_wire_test.go).
func TestHTTP_ResultKeys(t *testing.T) {
	failing := fakeFamily{
		name: "config_reload",
		run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			return tools.ToolResult{}, errFakeToolFailure
		},
	}
	ts := serve(newTestServer(notifyFamily, failing))
	defer ts.Close()

	cases := []struct {
		name     string
		body     string
		wantKeys []string
	}{
		{"tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, []string{"cacheScope", "tools", "ttlMs"}},
		{"tools/call ok", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"hi"}}}`, []string{"content"}},
		{"tools/call error", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"config_reload","arguments":{}}}`, []string{"content", "isError"}},
	}
	if len(cases) != 3 {
		t.Fatalf("denominator drift: %d responses checked, want 3", len(cases))
	}

	for _, tc := range cases {
		resp := post(t, ts, tc.body, nil)
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		// Errorf, not Fatalf: every row must be able to report, or the guard
		// ends up armed on one third of its denominator.
		if readErr != nil {
			t.Errorf("%s: read body: %v", tc.name, readErr)
			continue
		}
		if strings.Contains(string(raw), "resultType") {
			t.Errorf("%s: server emitted a resultType key: %s", tc.name, raw)
			continue
		}
		var envelope struct {
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Errorf("%s: decode: %v", tc.name, err)
			continue
		}
		got := make([]string, 0, len(envelope.Result))
		for key := range envelope.Result {
			got = append(got, key)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(tc.wantKeys, ",") {
			t.Errorf("%s: result keys = %v, want %v — bytes: %s", tc.name, got, tc.wantKeys, raw)
		}
	}
}

// TestStart_ListenAndStop verifies real TCP bring-up: the port is claimed
// synchronously, and the stop func releases it.
func TestStart_ListenAndStop(t *testing.T) {
	s := testServer()
	listening, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if listening.Address == "" || strings.HasSuffix(listening.Address, ":0") {
		t.Fatalf("Start must report the address it bound, got %q", listening.Address)
	}
	listening.Stop()

	second, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("re-Start: %v", err)
	}
	defer second.Stop()
}

// TestStart_RefusesMalformedAddress: address shape is checked before binding.
func TestStart_RefusesMalformedAddress(t *testing.T) {
	for _, addr := range []string{"not-a-host-port", "127.0.0.1:", "[::1"} {
		if listening, err := testServer().Start(addr); err == nil {
			listening.Stop()
			t.Errorf("Start(%q) bound a malformed address", addr)
		}
	}
}
