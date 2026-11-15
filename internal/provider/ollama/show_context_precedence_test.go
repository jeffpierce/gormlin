package ollama

import (
	"encoding/json"
	"testing"
)

// Synthetic conflicting keys protect deterministic parsing; they do not claim
// that a live supported Ollama model was observed returning conflicting keys.
func TestShowFactsContextPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		info    string
		details int64
		want    int64
	}{
		{
			name: "architecture before bare and other namespace",
			info: `{"general.architecture":"gemma4","gemma4.context_length":131072,
				"context_length":32768,"auxiliary.context_length":4096}`,
			details: 2048, want: 131072,
		},
		{
			name:    "bare before multiple suffixes",
			info:    `{"context_length":32768,"one.context_length":8192,"two.context_length":4096}`,
			details: 2048, want: 32768,
		},
		{
			name:    "missing architecture key permits bare",
			info:    `{"general.architecture":"gemma4","context_length":32768,"other.context_length":4096}`,
			details: 2048, want: 32768,
		},
		{
			name:    "sole legacy suffix",
			info:    `{"qwen3.context_length":262144}`,
			details: 2048, want: 262144,
		},
		{
			name:    "ambiguous suffixes retain details",
			info:    `{"one.context_length":8192,"two.context_length":4096}`,
			details: 2048, want: 2048,
		},
		{
			name: "ambiguous suffixes without details stay unknown",
			info: `{"one.context_length":8192,"two.context_length":4096}`,
		},
		{
			name:    "unreported info retains details",
			details: 2048, want: 2048,
		},
		{
			name: "invalid architecture value does not borrow other namespace",
			info: `{"general.architecture":"gemma4","gemma4.context_length":"invalid",
				"other.context_length":8192}`,
			details: 2048, want: 2048,
		},
		{
			name:    "zero retains details",
			info:    `{"context_length":0}`,
			details: 2048, want: 2048,
		},
		{
			name:    "negative retains details",
			info:    `{"context_length":-1}`,
			details: 2048, want: 2048,
		},
		{
			name:    "array is not a scalar context",
			info:    `{"context_length":[8192]}`,
			details: 2048, want: 2048,
		},
		{
			name:    "nonpositive details stay unknown",
			details: -1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var show showWire
			if tc.info != "" {
				if err := json.Unmarshal([]byte(tc.info), &show.ModelInfo); err != nil {
					t.Fatal(err)
				}
			}
			if tc.details != 0 {
				show.Details.ContextLength = &tc.details
			}
			if got := show.facts().trainedContext; got != tc.want {
				t.Fatalf("trained context = %d, want %d", got, tc.want)
			}
		})
	}
}
