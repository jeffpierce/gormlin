package standingagent

import (
	"errors"
	"strings"
	"testing"
)

// The project lead, 2026-10-27: an agent takes a soul entry, a role entry and an
// agent_instructions entry. agent_def names them by entry number.
func TestDecodeAgentDefReadsEntryNumbers(t *testing.T) {
	body, err := DecodeAgentDef([]byte(strings.Join([]string{
		`name: "Ada Lovelace"`, `enabled: true`, `standing: false`, `soul: 12`, `role: 13`, `agent_instructions: 14`,
		`database: personal`, `fallbacks[2]: model-a, "model,b"`, `contextWindow: 8192`, ``}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if body.Name == nil || *body.Name != "Ada Lovelace" || body.Enabled == nil || !*body.Enabled {
		t.Fatalf("decoded fields = %#v", body)
	}
	if body.Standing == nil || *body.Standing || body.Model != nil {
		t.Fatalf("presence not preserved: %#v", body)
	}
	if body.Soul == nil || *body.Soul != 12 || body.Role == nil || *body.Role != 13 || body.AgentInstructions == nil || *body.AgentInstructions != 14 {
		t.Fatalf("entry numbers = soul %v role %v agent_instructions %v", body.Soul, body.Role, body.AgentInstructions)
	}
	if body.Fallbacks == nil || len(*body.Fallbacks) != 2 || (*body.Fallbacks)[1] != "model,b" {
		t.Fatalf("fallbacks = %#v", body.Fallbacks)
	}
	if body.ContextWindow == nil || *body.ContextWindow != 8192 || body.Database == nil || *body.Database != "personal" {
		t.Fatalf("tuning = %#v", body)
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
		"inline instructions":    []byte("instructions: \"do things\"\n"),
		"persona object":         []byte("persona:\n  database: agents\n"),
		"invalid fallback count": []byte("fallbacks[2]: only-one\n"),
		"fractional entry":       []byte("soul: 1.5\n"),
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
		"zero soul entry":             "soul: 0\n",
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
