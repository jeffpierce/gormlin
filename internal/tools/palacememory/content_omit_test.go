package palacememory

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeSaveContentOmission(t *testing.T) {
	cases := []struct {
		name, args, wantErr string
		wantKeep            bool
	}{
		{"update omits content", `{"action":"save","database":"d","memory_id":5,"memory":{"archived":true}}`, "", true},
		{"update sends content", `{"action":"save","database":"d","memory_id":5,"memory":{"content":"x"}}`, "", false},
		{"update empty content", `{"action":"save","database":"d","memory_id":5,"memory":{"content":""}}`, "memory.content is empty", false},
		{"create omits content", `{"action":"save","database":"d","memory":{"subject":"s"}}`, "memory.content is required when creating", false},
		{"create empty content", `{"action":"save","database":"d","memory":{"content":""}}`, "memory.content is empty", false},
	}
	for _, c := range cases {
		p, err := decode(json.RawMessage(c.args))
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := p.Mutation().KeepContent; got != c.wantKeep {
			t.Fatalf("%s: KeepContent = %v, want %v", c.name, got, c.wantKeep)
		}
	}
}
