//go:build windows || darwin || linux

package cef

import (
	"encoding/json"
	"testing"
)

func TestDecodePageCanvasScheme(t *testing.T) {
	const reply = `{"id":3,"result":{"result":{"type":"number","value":2}}}`
	t.Run("CDP wire reply as forwarded by CEF", func(t *testing.T) {
		if got := decodePageCanvasScheme(unwrapCanvasCDPResult(t, reply)); got != 2 {
			t.Fatalf("scheme = %d, want 2 (first paint dark)", got)
		}
	})

	for _, tc := range []struct {
		name    string
		payload string
		want    int
	}{
		{"CEF method result", `{"result":{"type":"number","value":2}}`, 2},
		{"first paint light", `{"result":{"type":"number","value":1}}`, 1},
		{"post-load light", `{"result":{"type":"number","value":3}}`, 3},
		{"post-load dark", `{"result":{"type":"number","value":4}}`, 4},
		{"wire reply passed directly", reply, 0},
		{"malformed", `{"result":`, 0},
		{"missing value", `{"result":{"type":"number"}}`, 0},
		{"wrong type", `{"result":{"type":"object","value":2}}`, 0},
		{"out of range", `{"result":{"type":"number","value":5}}`, 0},
		{"exception", `{"result":{"type":"number","value":2},"exceptionDetails":{"text":"Uncaught"}}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodePageCanvasScheme([]byte(tc.payload)); got != tc.want {
				t.Fatalf("scheme = %d, want %d", got, tc.want)
			}
		})
	}
}

// CEF's protocol parser strips the outer result before calling
// on_dev_tools_method_result. Reproduce that boundary for the wire fixture.
func unwrapCanvasCDPResult(t *testing.T, reply string) []byte {
	t.Helper()
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(reply), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Result) == 0 {
		t.Fatal("wire fixture is missing its result payload")
	}
	return envelope.Result
}
