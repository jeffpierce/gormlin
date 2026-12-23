package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestQuotedNumberHint(t *testing.T) {
	const descriptor = `{"name":"echo","inputSchema":{"type":"object","properties":{"seed":{"type":["null","integer"]},"buy":{"type":"object","additionalProperties":{"type":"integer"},"properties":{"id":{"type":"string"}}},"mixed":{"type":["integer","string"]},"rate":{"type":"number"},"coded":{"type":"object","properties":{"id":{"type":"integer"}},"patternProperties":{"^i":{"type":"string"}}}}}}`
	const refusal = `{"content":[{"type":"text","text":"invalid arguments"}],"isError":true}`
	rig := newEventRig(t, slog.LevelInfo, func(w http.ResponseWriter, method string, id json.RawMessage, _ string) bool {
		var result string
		switch method {
		case "tools/list":
			result = `{"tools":[` + descriptor + `]}`
		case "tools/call":
			result = refusal
		default:
			return false
		}
		answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, id, result))
		return true
	})
	for _, tc := range []struct{ args, want string }{
		{`{"seed":"2"}`, `types arguments.seed as integer, and this call sent it as quoted text`},
		{`{"buy":{"acct_88121":"4242"}}`, `types arguments.buy.* as integer`},
		{`{"rate":"-1.25"}`, `types arguments.rate as number`},
		{`{"seed":2,"mixed":"2","buy":{"id":"12","grain":3}}`, ""},
		{`{"seed":"1.5","buy":{"grain":"01"},"rate":" 3"}`, ""},
		{`{"coded":{"id":"12"}}`, ""},
	} {
		got, err := rig.manager.Call(context.Background(), "fixture", "echo", json.RawMessage(tc.args))
		if err != nil || string(got.Result) != refusal {
			t.Fatalf("%s: result %s, err %v", tc.args, got.Result, err)
		}
		if tc.want == "" && len(got.Notes) != 0 || tc.want != "" && (len(got.Notes) != 1 || !strings.Contains(got.Notes[0], tc.want)) {
			t.Errorf("%s: notes %q, want %q", tc.args, got.Notes, tc.want)
		}
		if note := strings.Join(got.Notes, ""); strings.Contains(note, "4242") || strings.Contains(note, "88121") {
			t.Errorf("%s: the note repeats what the call sent: %q", tc.args, note)
		}
	}
}
