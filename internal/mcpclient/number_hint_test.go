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
	const descriptor = `{"name":"echo","inputSchema":{"type":"object","properties":{"seed":{"type":["null","integer"]},"buy":{"type":"object","additionalProperties":{"type":"integer"},"properties":{"id":{"type":"string"}}},"mixed":{"type":["integer","string"]},"rate":{"type":"number"}}}}`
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
		{`{"seed":"2"}`, `arguments.seed use the JSON number 2, not the text "2"`},
		{`{"buy":{"grain":"12"}}`, `arguments.buy.grain use the JSON number 12, not the text "12"`},
		{`{"rate":"-1.25"}`, `arguments.rate use the JSON number -1.25`},
		{`{"seed":2,"mixed":"2","buy":{"id":"12","grain":3}}`, ""},
		{`{"seed":"1.5","buy":{"grain":"01"},"rate":" 3"}`, ""},
	} {
		got, err := rig.manager.Call(context.Background(), "fixture", "echo", json.RawMessage(tc.args))
		if err != nil || string(got.Result) != refusal {
			t.Fatalf("%s: result %s, err %v", tc.args, got.Result, err)
		}
		if tc.want == "" && len(got.Notes) != 0 || tc.want != "" && (len(got.Notes) != 1 || !strings.Contains(got.Notes[0], tc.want)) {
			t.Errorf("%s: notes %q, want %q", tc.args, got.Notes, tc.want)
		}
	}
}
