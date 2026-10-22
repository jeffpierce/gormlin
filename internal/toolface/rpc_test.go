// ported from gormlin-app internal/mcp/server/rpc_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the handshake and list result types are this package's own,
// since W has no internal/mcp; the two registered fakes are registry-shaped.
// divergences: the served order assertion is NAME order, not registration
// order, because tools-contract.v1.md owns the served order in W and
// *tools.Registry.Definitions() sorts by name for the provider prompt-cache
// prefix requirement; the port manifest's row for this file states that
// adaptation ("serves W's tools-contract registry, already name-sorted,
// instead of the quarry's registration order"). Everything else the quarry
// asserted — a long description served byte-for-byte, the schema surviving,
// the version negotiation, the id echo, the notification rules and the error
// taxonomy — is unchanged.
package toolface

import (
	"encoding/json"
	"testing"
)

// TestHandleMessage_InitializeNegotiatesVersion verifies a supported requested
// version is echoed and an unknown one gets this face's latest.
func TestHandleMessage_InitializeNegotiatesVersion(t *testing.T) {
	s := New(Options{Name: "test-server", Version: "1.2.3", Instructions: "use wisely"})

	resp := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`)
	var init InitializeResult
	decodeResult(t, resp, &init)
	if init.ProtocolVersion != "2025-03-26" {
		t.Errorf("supported version not echoed: got %q", init.ProtocolVersion)
	}
	if init.ServerInfo.Name != "test-server" || init.ServerInfo.Version != "1.2.3" {
		t.Errorf("serverInfo wrong: %+v", init.ServerInfo)
	}
	if init.Instructions != "use wisely" {
		t.Errorf("instructions not carried: %q", init.Instructions)
	}
	if init.Capabilities.Tools == nil {
		t.Error("tools capability not advertised")
	}

	resp = handle(t, s, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	decodeResult(t, resp, &init)
	if init.ProtocolVersion != latestProtocolVersion {
		t.Errorf("unknown requested version should get latest %q, got %q", latestProtocolVersion, init.ProtocolVersion)
	}
}

// TestHandleMessage_EchoesStringID verifies a string request id round-trips
// verbatim — the reason this face has its own envelope instead of a *int id.
func TestHandleMessage_EchoesStringID(t *testing.T) {
	resp := handle(t, New(Options{}), `{"jsonrpc":"2.0","id":"abc-123","method":"ping"}`)
	if resp == nil {
		t.Fatal("no response to ping")
	}
	if string(resp.ID) != `"abc-123"` {
		t.Errorf("string id not echoed verbatim: got %s", resp.ID)
	}
}

// TestHandleMessage_NotificationsGetNoResponse covers both explicit
// notifications/* methods and id-less requests.
func TestHandleMessage_NotificationsGetNoResponse(t *testing.T) {
	s := New(Options{})
	if resp := handle(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); resp != nil {
		t.Errorf("notifications/initialized should produce no response, got %+v", resp)
	}
	if resp := handle(t, s, `{"jsonrpc":"2.0","method":"tools/list"}`); resp != nil {
		t.Errorf("id-less request cannot be answered, got %+v", resp)
	}
}

// TestHandleMessage_Errors covers the protocol-level error taxonomy.
func TestHandleMessage_Errors(t *testing.T) {
	s := New(Options{})

	if resp := handle(t, s, `{not json`); resp == nil || resp.Error == nil || resp.Error.Code != codeParseError {
		t.Errorf("malformed JSON should be a parse error, got %+v", resp)
	}
	if resp := handle(t, s, `{"jsonrpc":"1.0","id":1,"method":"ping"}`); resp == nil || resp.Error == nil || resp.Error.Code != codeInvalidRequest {
		t.Errorf("wrong jsonrpc version should be invalid request, got %+v", resp)
	}
	if resp := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`); resp == nil || resp.Error == nil || resp.Error.Code != codeMethodNotFound {
		t.Errorf("unsupported method should be method-not-found, got %+v", resp)
	}
}

// TestHandleMessage_ToolsList verifies the served order, schema pass-through,
// and that a long description is served WHOLE. The quarry's version of this
// test once asserted the OPPOSITE of the description row — that an oversized
// description was trimmed to a 2000-byte budget — pinning a self-inflicted
// truncation with no established external justification. A long description
// reaching the client byte-for-byte is the invariant that is wanted forever.
func TestHandleMessage_ToolsList(t *testing.T) {
	const budget = 2000 // an arbitrary "clearly oversized" probe length, no longer a real budget
	long := make([]byte, 0, 3*budget)
	for len(long) < 2*budget {
		long = append(long, []byte("A paragraph of tool documentation that keeps going.\n\n")...)
	}
	s := newTestServer(
		fakeFamily{name: "b_second", description: string(long)},
		fakeFamily{name: "a_first", description: "short", schema: `{"type":"object","properties":{"q":{"type":"string"}}}`},
	)

	resp := handle(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
	var list ToolsListResult
	decodeResult(t, resp, &list)

	if len(list.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(list.Tools))
	}
	// Name order, which is what W's registry serves.
	if list.Tools[0].Name != "a_first" || list.Tools[1].Name != "b_second" {
		t.Errorf("served order is not name order: %s, %s", list.Tools[0].Name, list.Tools[1].Name)
	}
	if list.Tools[1].Description != string(long) {
		t.Errorf("long description was altered in transit: got %d bytes, want %d bytes",
			len(list.Tools[1].Description), len(long))
	}
	var schema map[string]any
	if err := json.Unmarshal(list.Tools[0].InputSchema, &schema); err != nil {
		t.Fatalf("inputSchema not valid JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Errorf("schema content lost: %+v", schema)
	}
}
