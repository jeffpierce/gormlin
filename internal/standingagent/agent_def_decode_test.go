package standingagent

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeAgentDefPreservesPresenceAndNestedRefs(t *testing.T) {
	body, err := DecodeAgentDef([]byte("name: \"Ada Lovelace\"\nenabled: true\nstanding: false\ninstructions: \"line one\\nline two\"\ndatabase: personal\nfallbacks[2]: model-a, \"model,b\"\ncontextWindow: 8192\npersona:\n  database: agents\n  memory_id: 12\n  digest: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"))
	if err != nil {
		t.Fatal(err)
	}
	if body.Name == nil || *body.Name != "Ada Lovelace" || body.Enabled == nil || !*body.Enabled {
		t.Fatalf("decoded fields = %#v", body)
	}
	if body.Standing == nil || *body.Standing || body.Model != nil {
		t.Fatalf("presence not preserved: %#v", body)
	}
	if body.Fallbacks == nil || len(*body.Fallbacks) != 2 || (*body.Fallbacks)[1] != "model,b" {
		t.Fatalf("fallbacks = %#v", body.Fallbacks)
	}
	if body.ContextWindow == nil || *body.ContextWindow != 8192 {
		t.Fatalf("context window = %#v", body.ContextWindow)
	}
	if body.Database == nil || *body.Database != "personal" {
		t.Fatalf("personal database = %#v", body.Database)
	}
	if body.Persona == nil || body.Persona.Database != "agents" || body.Persona.MemoryID != 12 {
		t.Fatalf("persona = %#v", body.Persona)
	}
	if body.Instructions == nil || *body.Instructions != "line one\nline two" || (*body.Fallbacks)[1] != "model,b" {
		t.Fatalf("escaped string or quoted array item lost: %#v", body)
	}
}

func TestDecodeAgentDefRejectsNonCanonicalBodies(t *testing.T) {
	cases := map[string][]byte{
		"invalid UTF-8":          {0xff},
		"unknown field":          []byte("name: Ada\nextra: value\n"),
		"duplicate field":        []byte("name: Ada\nname: Bea\n"),
		"duplicate array field":  []byte("fallbacks[1]: a\nfallbacks[2]: b, c\n"),
		"trailing root value":    []byte("name: Ada\nfalse\n"),
		"removed binding field":  []byte("defaultModelBindingID: old-id\n"),
		"bad nested indentation": []byte("persona:\n database: agents\n"),
		"invalid fallback count": []byte("fallbacks[2]: only-one\n"),
		"imprecise memory id":    []byte("persona:\n  database: agents\n  memory_id: 9007199254740993\n  digest: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeAgentDef(input)
			var protocolErr *ProtocolError
			if !errors.As(err, &protocolErr) {
				t.Fatalf("error = %v, want *ProtocolError", err)
			}
		})
	}
}

func TestDecodeAgentDefValidatesNameAndReferences(t *testing.T) {
	for name, input := range map[string]string{
		"blank name":                  "name: \"   \"\n",
		"long name":                   "name: \"" + strings.Repeat("a", 129) + "\"\n",
		"invalid reference digest":    "persona:\n  database: agents\n  memory_id: 1\n  digest: nope\n",
		"blank personal database":     "database: \" \"\n",
		"oversized personal database": "database: " + strings.Repeat("a", MaxPalaceDatabaseBytes+1) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeAgentDef([]byte(input))
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("error = %v, want *ValidationError", err)
			}
		})
	}
}
