// ported from gormlin-app internal/mcp/server/starton_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the served-set assertion reads this package's own
// ToolsListResult, and Start/StartOn return a Listening carrying the bound
// address.
// divergences: the project lead's Palace ruling 2 — the quarry file's four bearer-token
// tests (TestBearer_UnsetFaceNeedsNoHeader, _RequiredTokenGatesEveryRequest,
// _SchemeIsCaseInsensitive, _CoversTheHookPathToo) are NOT carried, because v1
// implements no bearer token: they would test a feature this face deliberately
// does not have. They return with the token, against listener.go's gateRequest,
// which is the reserved gate point they assert on.
package toolface

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
)

// dialTools issues a real tools/list over TCP against addr.
func dialTools(t *testing.T, addr string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	return resp
}

// The whole point of StartOn: the CALLER binds :0, so the CALLER can read the
// assigned port — and the port is real, nonzero, and actually serving. The
// pre-StartOn failure mode was never a crash; it was a live server nobody could
// dial, which is why a test that only asserted "Start returned no error" would
// have reported success the whole time.
func TestStartOn_EphemeralPortIsDiscoverableAndServing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener addr is %T, want *net.TCPAddr", ln.Addr())
	}
	if addr.Port == 0 {
		t.Fatal("assigned port is 0 — the OS did not actually assign one")
	}
	t.Logf("ephemeral port assigned before serving: %d", addr.Port)

	listening := testServer().StartOn(ln)
	defer listening.Stop()
	if listening.Address != addr.String() {
		t.Fatalf("StartOn reported %q, want the listener's own %q", listening.Address, addr.String())
	}

	resp := dialTools(t, addr.String())
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list: status %d, want 200", resp.StatusCode)
	}
	var envelope struct {
		Result ToolsListResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(envelope.Result.Tools) != 1 || envelope.Result.Tools[0].Name != "notify" {
		t.Fatalf("served set = %+v, want exactly [notify]", envelope.Result.Tools)
	}
}

// Start must bind synchronously — so a taken port errors HERE, not in a
// background log line after boot claims success — and its stop func must
// release the port.
func TestStart_StillBindsSynchronouslyAndReleases(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()

	// Occupied: Start must fail at the call, not asynchronously.
	if listening, startErr := testServer().Start(addr); startErr == nil {
		listening.Stop()
		t.Fatal("Start on an occupied port must return an error synchronously")
	}
	ln.Close()

	listening, err := testServer().Start(addr)
	if err != nil {
		t.Fatalf("Start on a freed port: %v", err)
	}
	resp := dialTools(t, addr)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.StatusCode)
	}
	listening.Stop()

	// The port is releasable — re-binding it proves Stop closed the listener.
	reln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("Stop did not release the port: %v", err)
	}
	reln.Close()
}
