package toolface

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// (c) Raw requests under the current revision, checked byte for byte where the
// SDK defines the answer: an unknown method is 404 with -32601, an Mcp-Name that
// disagrees with the body is the SDK's header-mismatch error, ping is a removed
// method (404, -32601) while a 2025-06-18 ping is still {}, and every result
// carries resultType and the server's identity in _meta.
func TestCurrentRevisionRawWire(t *testing.T) {
	logs := &syncBuffer{}
	s := runCallFaceWithLog(logs, notifyFamily)
	listening := startFace(t, s)
	address := listening.Address
	type envelope struct {
		Result map[string]json.RawMessage `json:"result"`
		Error  *ErrorObject               `json:"error"`
	}
	decode := func(label string, body []byte) envelope {
		t.Helper()
		var got envelope
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("%s: body is not JSON-RPC: %q", label, body)
		}
		return got
	}

	status, header, body := rawPost(t, address, `{"jsonrpc":"2.0","id":1,"method":"foo/bar","params":{`+currentMeta+`}}`,
		currentHeaders("foo/bar", ""))
	if got := decode("unknown method", body); status != http.StatusNotFound || got.Error == nil || got.Error.Code != -32601 ||
		!strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("unknown method: %d %s", status, body)
	}

	status, _, body = rawPost(t, address,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"hi"},`+currentMeta+`}}`,
		currentHeaders("tools/call", "other_tool"))
	if got := decode("Mcp-Name mismatch", body); status != http.StatusBadRequest || got.Error == nil || got.Error.Code != -32020 ||
		!strings.Contains(got.Error.Message, "Mcp-Name header value 'other_tool' does not match body value 'notify'") {
		t.Fatalf("Mcp-Name mismatch: %d %s", status, body)
	}

	older := currentHeaders("tools/list", "")
	older["Mcp-Protocol-Version"] = "2025-06-18"
	status, _, body = rawPost(t, address, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+currentMeta+`}}`, older)
	if got := decode("protocol header disagrees with _meta", body); status != http.StatusBadRequest || got.Error == nil ||
		got.Error.Code != -32020 || !strings.Contains(got.Error.Message, `header "2025-06-18" does not match`) {
		t.Fatalf("protocol header disagreeing with _meta: %d %s", status, body)
	}
	missing := currentHeaders("tools/list", "")
	delete(missing, "Mcp-Method")
	status, _, body = rawPost(t, address, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+currentMeta+`}}`, missing)
	if got := decode("missing Mcp-Method", body); status != http.StatusBadRequest || got.Error == nil || got.Error.Code != -32020 ||
		got.Error.Message != "missing required Mcp-Method header" {
		t.Fatalf("missing Mcp-Method: %d %s", status, body)
	}
	future := strings.ReplaceAll(currentMeta, "2026-07-28", "2099-01-01")
	futureHeaders := currentHeaders("tools/list", "")
	futureHeaders["Mcp-Protocol-Version"] = "2099-01-01"
	status, _, body = rawPost(t, address, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+future+`}}`, futureHeaders)
	if got := decode("unsupported version", body); status != http.StatusBadRequest || got.Error == nil || got.Error.Code != -32022 ||
		!strings.Contains(string(got.Error.Data), `"supported":["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]`) {
		t.Fatalf("unsupported version: %d %s", status, body)
	}

	status, _, body = rawPost(t, address, `{"jsonrpc":"2.0","id":3,"method":"ping","params":{`+currentMeta+`}}`,
		currentHeaders("ping", ""))
	if got := decode("current ping", body); status != http.StatusNotFound || got.Error == nil || got.Error.Code != -32601 {
		t.Fatalf("ping under 2026-07-28: %d %s", status, body)
	}
	status, _, body = rawPost(t, address, `{"jsonrpc":"2.0","id":4,"method":"ping"}`,
		map[string]string{"Mcp-Protocol-Version": "2025-06-18"})
	if status != http.StatusOK || strings.TrimSpace(string(body)) != `{"jsonrpc":"2.0","id":4,"result":{}}` {
		t.Fatalf("ping under 2025-06-18: %d %s", status, body)
	}

	for _, request := range []struct{ method, name, body string }{
		{"tools/list", "", `{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{` + currentMeta + `}}`},
		{"tools/call", "notify", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"hi"},` + currentMeta + `}}`},
	} {
		status, header, body = rawPost(t, address, request.body, currentHeaders(request.method, request.name))
		got := decode(request.method, body)
		var meta map[string]json.RawMessage
		_ = json.Unmarshal(got.Result["_meta"], &meta)
		if status != http.StatusOK || string(got.Result["resultType"]) != `"complete"` || header.Get("Mcp-Session-Id") != "" ||
			string(meta["io.modelcontextprotocol/serverInfo"]) != `{"name":"gormlin-palace","version":"test"}` {
			t.Fatalf("%s under 2026-07-28: %d %s", request.method, status, body)
		}
		t.Logf("%s under 2026-07-28: %s", request.method, body)
	}
	logs.waitRecord(t, "tool face client seen", map[string]any{"client": "raw-probe", "protocol": "2026-07-28", "era": "current"})
}

// runCallFaceWithLog is runCallFace's face with a logger the SDK's goroutines
// may write to while the test reads.
func runCallFaceWithLog(logs *syncBuffer, families ...fakeFamily) *Server {
	face := seam.FaceConfig{ID: "run-face", Enabled: true, Label: testFaceLabel, Families: faceNames(families...)}
	return New(Options{Name: "gormlin-palace", Version: "test", Label: face.Identity(), FaceID: face.ID,
		Registry: faceRegistry(families...), Policy: NewPolicy(face, face.Families), Families: face.Families,
		Role: testRole, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools, Log: logs.logger()})
}
