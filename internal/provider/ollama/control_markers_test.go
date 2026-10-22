package ollama

import "testing"

// The marker can arrive split across 2 or 3 stream chunks; every split point
// must yield the same stripped reasoning.
func TestReasoningFilterStripsMarkerSplitAcrossChunks(t *testing.T) {
	full := gemmaChannelOpen + "\r\nthink <channel|> more" + gemmaChannelClose
	const want = "think <channel|> more"
	run := func(parts ...string) string {
		f := &reasoningFilter{}
		out := ""
		for _, p := range parts {
			out += f.push(p)
		}
		return out + f.finish()
	}
	for i := 0; i <= len(full); i++ {
		if got := run(full[:i], full[i:]); got != want {
			t.Fatalf("2-way split at %d: got %q", i, got)
		}
		for j := i; j <= len(full); j++ {
			if got := run(full[:i], full[i:j], full[j:]); got != want {
				t.Fatalf("3-way split at %d,%d: got %q", i, j, got)
			}
		}
	}
	if got := run("<|chan", "nel>x"); got != "<|channel>x" {
		t.Fatalf("non-matching prefix altered: %q", got)
	}
}
