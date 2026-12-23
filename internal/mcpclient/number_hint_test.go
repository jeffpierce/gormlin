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
	// Each schema is its own tool; all are sent {"id":"123"} or {"in":{"id":"123"}}.
	const integerID = `"properties":{"id":{"type":"integer"}}`
	dialects := []struct {
		schema, args string
		hint         bool
	}{
		{`{"type":"object",` + integerID + `}`, `{"id":"123"}`, true},
		{`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object",` + integerID + `}`, `{"id":"123"}`, true},
		{`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object",` + integerID + `}`, `{"id":"123"}`, true},
		{`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","definitions":{"s":{"type":"string"}},"properties":{"id":{"$ref":"#/definitions/s","type":"integer"}}}`, `{"id":"123"}`, false},
		{`{"type":"object","$defs":{"o":{"type":"object"}},"properties":{"in":{"$ref":"#/$defs/o","type":"object",` + integerID + `}}}`, `{"in":{"id":"123"}}`, false},
		{`{"type":"object","$ref":"#/$defs/o","$defs":{"o":{"type":"object"}},` + integerID + `}`, `{"id":"123"}`, false},
		{`{"type":"object","properties":{"id":{"$dynamicRef":"#s","type":"integer"}}}`, `{"id":"123"}`, false},
		{`{"type":"object","properties":{"id":{"$recursiveRef":"#","type":"integer"}}}`, `{"id":"123"}`, false},
		{`{"$schema":"https://example.com/dialect","type":"object",` + integerID + `}`, `{"id":"123"}`, false},
	}
	tools := descriptor
	for i, tc := range dialects {
		tools += fmt.Sprintf(`,{"name":"dialect%d","inputSchema":%s}`, i, tc.schema)
	}
	const refusal = `{"content":[{"type":"text","text":"invalid arguments"}],"isError":true}`
	rig := newEventRig(t, slog.LevelInfo, func(w http.ResponseWriter, method string, id json.RawMessage, _ string) bool {
		var result string
		switch method {
		case "tools/list":
			result = `{"tools":[` + tools + `]}`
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
	for i, tc := range dialects {
		got, err := rig.manager.Call(context.Background(), "fixture", fmt.Sprintf("dialect%d", i), json.RawMessage(tc.args))
		if err != nil || string(got.Result) != refusal {
			t.Fatalf("%s: result %s, err %v", tc.schema, got.Result, err)
		}
		if hinted := len(got.Notes) == 1 && strings.Contains(got.Notes[0], "id as integer"); hinted != tc.hint || !tc.hint && len(got.Notes) != 0 {
			t.Errorf("%s: notes %q, want a hint: %v", tc.schema, got.Notes, tc.hint)
		}
	}
}
