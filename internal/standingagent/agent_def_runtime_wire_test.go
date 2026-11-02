package standingagent

import "testing"

// The Admin Agents page (frontend/src/admin/agentRuntime.ts) writes these exact
// lines for the runtime overrides; the decoder must accept them.
func TestDecodeAgentDefAdminRuntimeLines(t *testing.T) {
	body := "name: \"Sandy\"\nenabled: true\nstanding: true\nsoul: 1\nrole: 2\nagent_instructions: 3\n" +
		"model: \"llama3:8b\"\nfallbacks[2]: \"model-a\",\"model,b\"\neffort: \"high\"\nmaxTokens: 2000\ncontextWindow: 8192\ntemperature: 0.5\ndatabase: \"personal\"\n"
	got, err := DecodeAgentDef([]byte(body))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Model == nil || *got.Model != "llama3:8b" || got.Fallbacks == nil || len(*got.Fallbacks) != 2 || (*got.Fallbacks)[1] != "model,b" ||
		got.MaxTokens == nil || *got.MaxTokens != 2000 || got.Temperature == nil || *got.Temperature != 0.5 || got.Database == nil || *got.Database != "personal" {
		t.Fatalf("decoded wrong: %+v", got)
	}
}
