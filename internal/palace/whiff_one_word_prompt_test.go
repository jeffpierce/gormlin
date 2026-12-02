package palace

import (
	"context"
	"testing"
)

// The one-word rule (whiff_lexical_admission.go) is for a PROMPT of one
// meaningful word. On c25eb8ffe it counted per segment, so the segment
// 'I like Option C.' of Jeff's 12:45 prompt admitted six memories on the
// single word 'option' (w2rank_review2 R2).
func TestOneWordRuleCountsThePromptNotTheSegment(t *testing.T) {
	long := "I like Option C. Let's do it. Because what makes *all* the difference in LLM performance is getting " +
		"the right shit into your context at the right time since LLMs rarely search memory items on their own, so whiffs have to git gud"
	for _, tc := range []struct {
		prompt, segment string
		one             bool
	}{
		{long, "I like Option C.", false},
		{"birthday?", "birthday?", true},
		{"Jeff's birthday?", "Jeff's birthday?", false},
	} {
		run := &whiffRun{ctx: context.Background(), promptShape: whiffPromptShape(tc.prompt)}
		run.notePromptSensitivity(tc.prompt)
		source := run.admissionSource(WhiffSegment{Text: tc.segment}, tc.segment)
		if (source.queryTerms == 1) != tc.one {
			t.Fatalf("%q in %q: queryTerms=%d, one-word rule applies=%v, want %v",
				tc.segment, tc.prompt, source.queryTerms, source.queryTerms == 1, tc.one)
		}
	}
}
