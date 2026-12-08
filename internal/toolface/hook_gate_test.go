package toolface

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// /hook sits behind the same browser defence as the MCP path. A hook client
// (Claude Code's "type": "http" hook, or curl -d) sends no Origin and addresses
// the bound literal, so it is served whatever its Content-Type; a web page
// carries an Origin, or under DNS rebinding a foreign Host, and is refused
// with the gate's receipt before the hook runs.
func TestHookPassesTheBrowserGate(t *testing.T) {
	logs := &syncBuffer{}
	reached := make(chan string, 8)
	server := New(Options{Log: logs.logger(), Hook: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached <- r.Header.Get("Origin") + "|" + r.Host
		w.WriteHeader(http.StatusOK)
	})})
	address := startFace(t, server).Address
	post := func(contentType, origin, host string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://"+address+"/hook",
			strings.NewReader(`{"session_id":"gate-test","hook_event_name":"UserPromptSubmit","prompt":"hi"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", contentType)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if host != "" {
			req.Host = host
		}
		resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}, Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, contentType := range []string{"application/json", "application/x-www-form-urlencoded"} {
		if status := post(contentType, "", ""); status != http.StatusOK {
			t.Fatalf("hook client with %s: status %d, want 200", contentType, status)
		}
		select {
		case got := <-reached:
			if got != "|"+address {
				t.Fatalf("hook saw %q, want no Origin and Host %s", got, address)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("hook client with %s never reached the hook", contentType)
		}
	}
	for _, refusal := range []struct {
		label, origin, host, cause string
	}{
		{"cross-origin page", "https://evil.example", "", "origin_present"},
		{"rebound name", "", "rebind.evil.example" + address[strings.LastIndex(address, ":"):], "host_mismatch"},
	} {
		if status := post("text/plain", refusal.origin, refusal.host); status != http.StatusForbidden {
			t.Fatalf("%s: status %d, want 403", refusal.label, status)
		}
		logs.waitRecord(t, "tool face refused a request", map[string]any{"cause": refusal.cause, "status": 403})
	}
	select {
	case got := <-reached:
		t.Fatalf("a refused browser request reached the hook: %q", got)
	default:
	}
}
