package openaicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCompatOverflow(t *testing.T) {
	const code = "context_length_exceeded"
	const counts = "maximum context length is 8,192 tokens. However, your messages resulted in 9123 tokens."
	for _, tc := range []struct {
		name, code, message string
		overflow, numbers   bool
	}{
		{"numbers", code, counts, true, true}, {"unspecified", code, "limit hit for model 12345", true, false}, {"other", "not_documented", counts, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run{a: &Adapter{host: "test"}}
			typed := r.typedFor(400, errInfo{Code: tc.code, Message: tc.message + " private_body", Param: "messages"}, nil)
			over, ok := seam.ContextOverflowOf(&typed, nil)
			if ok != tc.overflow || !ok && typed.Code != seam.CodeProviderRejected {
				t.Fatalf("classification: %v", typed.Code)
			}
			if !ok {
				return
			}
			raw, err := json.Marshal(typed)
			if err != nil || strings.Contains(string(raw), "private_body") || over.ProviderCode != code || over.Provider != "openaicompat" {
				t.Fatal("overflow did not preserve only documented evidence")
			}
			if tc.numbers {
				if over.LimitTokens == nil || *over.LimitTokens != 8192 || over.RequestedTokens == nil || *over.RequestedTokens != 9123 || over.LimitSource != seam.OverflowLimitFromError {
					t.Fatal("missing provider counts")
				}
			} else if over.LimitTokens != nil || over.RequestedTokens != nil {
				t.Fatal("invented counts")
			}
		})
	}
}
