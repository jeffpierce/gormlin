package toolface

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What a client that speaks only 2025-06-18 relied on before the SDK, raw:
// initialize echoes its three versions, everything is POST with no session id
// issued or required, answers are application/json, notifications are 202, ping
// is {}, the list is name-sorted with descriptions whole and schemas verbatim,
// a refusal is a result naming the face, and the gate and body refusals keep
// their statuses and receipts.
func TestLegacyClientRawWire(t *testing.T) {
	logs := &syncBuffer{}
	long := strings.Repeat("A paragraph of tool documentation that keeps going.\n\n", 80)
	s := runCallFaceWithLog(logs,
		fakeFamily{name: "b_second", description: long},
		fakeFamily{name: "a_first", description: "short", schema: largeNumberSchema})
	s.opts.MaxBodyBytes = 4096
	listening := startFace(t, s)
	address := listening.Address
	legacy := map[string]string{"Mcp-Protocol-Version": "2025-06-18"}

	for _, version := range []string{"2025-06-18", "2025-03-26", "2024-11-05"} {
		status, header, body := rawPost(t, address, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+
			version+`","capabilities":{},"clientInfo":{"name":"legacy-raw","version":"9"}}}`, nil)
		if status != 200 || !strings.HasPrefix(header.Get("Content-Type"), "application/json") || header.Get("Mcp-Session-Id") != "" ||
			!strings.Contains(string(body), `"protocolVersion":"`+version+`"`) || !strings.Contains(string(body), `"capabilities":{"tools":{}}`) {
			t.Fatalf("initialize %s: %d %v %s", version, status, header, body)
		}
	}
	for _, notification := range []string{`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`} {
		if status, _, body := rawPost(t, address, notification, legacy); status != http.StatusAccepted || len(body) != 0 {
			t.Fatalf("notification %s: %d %q", notification, status, body)
		}
	}
	if status, _, body := rawPost(t, address, `{"jsonrpc":"2.0","id":"abc-123","method":"ping"}`, legacy); status != 200 ||
		strings.TrimSpace(string(body)) != `{"jsonrpc":"2.0","id":"abc-123","result":{}}` {
		t.Fatalf("ping: %d %s", status, body)
	}

	// No initialize on this connection and no session id: a stateless face
	// answers any request on its own.
	status, header, body := rawPost(t, address, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, legacy)
	var list struct {
		Result ToolsListResult `json:"result"`
	}
	if err := json.Unmarshal(body, &list); err != nil || status != 200 || header.Get("Mcp-Session-Id") != "" {
		t.Fatalf("tools/list: %d %s %v", status, body, err)
	}
	if len(list.Result.Tools) != 2 || list.Result.Tools[0].Name != "a_first" || list.Result.Tools[1].Name != "b_second" ||
		list.Result.Tools[1].Description != long || string(list.Result.Tools[0].InputSchema) != largeNumberSchema {
		t.Fatalf("tools/list not name-sorted, whole and verbatim: %s", body)
	}

	// A refusal is an isError result carrying the owner's code and the face.
	refusing := New(Options{Label: "no-policy-face", Registry: faceRegistry(notifyFamily),
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools, Log: logs.logger()})
	refusingAt := startFace(t, refusing).Address
	status, _, body = rawPost(t, refusingAt, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":{}}}`, legacy)
	if status != 200 || !strings.Contains(string(body), `"isError":true`) ||
		!strings.Contains(string(body), `ERR-TOOL-DENIED: tool face \"no-policy-face\" refused \"notify\"`) {
		t.Fatalf("refusal: %d %s", status, body)
	}

	for _, refusal := range []struct {
		label   string
		status  int
		body    string
		headers map[string]string
		receipt map[string]any
	}{
		{"origin", 403, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example.com"},
			map[string]any{"cause": "origin_present", "status": 403}},
		{"content type", 415, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Content-Type": "text/plain"},
			map[string]any{"cause": "content_type", "status": 415}},
		{"batch", 400, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil, nil},
		{"over-bound", 413, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", 5000) + `"}}`, nil,
			map[string]any{"bound_bytes": 4096, "status": 413}},
	} {
		status, _, body := rawPost(t, address, refusal.body, refusal.headers)
		if status != refusal.status {
			t.Fatalf("%s: %d %s, want %d", refusal.label, status, body, refusal.status)
		}
		if refusal.label == "batch" && !strings.Contains(string(body), `"code":-32600`) {
			t.Fatalf("batch body: %s", body)
		}
		if refusal.label == "over-bound" && !strings.Contains(string(body), "4096-byte bound") {
			t.Fatalf("over-bound body does not name the bound: %s", body)
		}
		if refusal.receipt != nil {
			msg := "tool face refused a request"
			if refusal.label == "over-bound" {
				msg = "tool face refused an over-bound body"
			}
			logs.waitRecord(t, msg, refusal.receipt)
		}
	}
	rebound, _ := http.NewRequest(http.MethodPost, "http://"+address+"/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	rebound.Host = "rebind.example.com"
	rebound.Header.Set("Content-Type", "application/json")
	if resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}}).Do(rebound); err != nil || resp.StatusCode != 403 {
		t.Fatalf("foreign Host: %v %v", resp, err)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, "http://"+address+"/", nil)
		req.Header.Set("User-Agent", "legacy-raw/9")
		resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}}).Do(req)
		if err != nil || resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != http.MethodPost {
			t.Fatalf("%s: %v %v", method, resp, err)
		}
		resp.Body.Close()
		logs.waitRecord(t, "tool face answered a non-POST request 405", map[string]any{"method": method, "user_agent": "legacy-raw/9"})
	}
	logs.waitRecord(t, "tool face client seen", map[string]any{"client": "legacy-raw", "client_version": "9", "protocol": "2024-11-05"})
}

// A legacy client that initialized against one face process keeps working
// against the next one on the same address: there is no session to expire, so
// no 404 "session not found" after Gormlin restarts.
func TestLegacyClientSurvivesFaceRestart(t *testing.T) {
	ctx := context.Background()
	first := newTestServer(notifyFamily)
	listening, err := first.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listening.Address
	rec := newRecorder()
	session := connect(t, address, "2025-06-18", nil, rec)
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: map[string]any{"msg": "before"}}); err != nil {
		t.Fatal(err)
	}
	listening.Stop()

	second := newTestServer(notifyFamily)
	restarted, err := second.Start(address)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Stop()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: map[string]any{"msg": "after"}})
	if err != nil || result.IsError || firstText(t, result) != "echo:after" {
		t.Fatalf("call after restart: %v %+v (%s)", err, result, describeExchanges(rec))
	}
	for _, seen := range rec.exchanges() {
		if seen.status == http.StatusNotFound {
			t.Fatalf("a request met 404: %s", describeExchanges(rec))
		}
	}
}
