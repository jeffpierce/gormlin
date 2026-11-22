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

func TestDecodeSaveListOmission(t *testing.T) {
	cases := []struct {
		name, args string
		kw, tg, fd bool
	}{
		{"all omitted", `{"action":"save","database":"d","memory_id":5,"memory":{"archived":true}}`, true, true, true},
		{"explicit empty and false", `{"action":"save","database":"d","memory_id":5,"memory":{"keywords":[],"tags":["a"],"foundational":false}}`, false, false, false},
		{"create keeps nothing", `{"action":"save","database":"d","memory":{"content":"x"}}`, false, false, false},
	}
	for _, c := range cases {
		p, err := decode(json.RawMessage(c.args))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		m := p.Mutation()
		if m.KeepKeywords != c.kw || m.KeepTags != c.tg || m.KeepFoundational != c.fd {
			t.Fatalf("%s: keep kw/tags/found = %v/%v/%v", c.name, m.KeepKeywords, m.KeepTags, m.KeepFoundational)
		}
	}
}
