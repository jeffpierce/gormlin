package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestReplayJSONIncrementalGrammar(t *testing.T) {
	for _, text := range []string{
		`{"kind":"message","value":[null,true,false,-1.3e+4,{"escaped":"\\\"\\u1234"}]}`,
		`{"VALUE":1,"kind":"fact","unrelated":{"z":[1,2,3]}}`,
		`{"unused":"` + strings.Repeat("x", 1<<20) + `","kind":"fact"}`,
	} {
		if !json.Valid([]byte(text)) {
			t.Fatalf("invalid fixture: %.80s", text)
		}
		fields, err := replayJSONFields(context.Background(), strings.NewReader(text), "kind", "value")
		if err != nil || fields["kind"].end <= fields["kind"].start {
			t.Fatalf("valid JSON fields=%+v err=%v", fields, err)
		}
	}
	for _, text := range []string{
		`{"kind":"fact","value":[1,]}`,
		`{"kind":"fact","value":01}`,
		`{"kind":"fact","value":"bad\q"}`,
		`{"kind":"fact","value":{"x":true`,
		`{"kind":"one","KIND":"two"}`,
	} {
		if _, err := replayJSONFields(context.Background(), strings.NewReader(text), "kind", "value"); err == nil {
			t.Fatalf("accepted ambiguous or malformed JSON: %s", text)
		}
	}
}
