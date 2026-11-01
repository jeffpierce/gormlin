package outcome

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnknownHTTP429Classification(t *testing.T) {
	for _, source := range []string{"anthropic.messages", "openai.responses", "gemini.generateContent", "ollama.chat"} {
		t.Run(source, func(t *testing.T) {
			delay := int64(1500)
			got := Classify(context.Background(), seam.ClassificationEvidence{
				Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
				Evidence: []seam.Evidence{{Source: source, ProviderStatus: "429", ProviderRequestID: "req-429", RetryAfterMS: &delay}},
			})
			if got.Code != seam.CodeProviderRejected || got.Retryability != seam.RetryCauseDependent {
				t.Fatalf("unknown 429 classification = %+v", got)
			}
			if got.UnderlyingCause.ProviderStatus != "429" || got.UnderlyingCause.ProviderRequestID != "req-429" ||
				got.UnderlyingCause.RetryAfterMS == nil || *got.UnderlyingCause.RetryAfterMS != delay {
				t.Fatalf("rate limit evidence lost: %+v", got.UnderlyingCause)
			}
			if !strings.Contains(got.Message, "cannot confirm") {
				t.Fatalf("unknown 429 message claimed a cause: %q", got.Message)
			}
		})
	}
}

func TestOpenAI429CategorySurvivesWireAndClassification(t *testing.T) {
	for _, tc := range []struct {
		category string
		code     seam.Code
		retry    seam.Retryability
		message  string
	}{
		{"insufficient_quota", seam.CodeProviderRejected, seam.RetryExplicitPolicyOnly, "insufficient API quota"},
		{"rate_limit_exceeded", seam.CodeRateLimited, seam.RetrySafeAfterBackoff, "HTTP 429"},
	} {
		t.Run(tc.category, func(t *testing.T) {
			raw, err := json.Marshal(seam.Evidence{Source: "openai.responses", ProviderStatus: "429", ProviderErrorCode: tc.category})
			if err != nil {
				t.Fatal(err)
			}
			var row seam.Evidence
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			got := Classify(context.Background(), seam.ClassificationEvidence{Phase: seam.PhaseProvider,
				Outcome: seam.OutcomeFailed, Binding: &seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-API-HTTP"},
				Evidence: []seam.Evidence{row}})
			if got.Code != tc.code || got.Retryability != tc.retry || !strings.Contains(got.Message, tc.message) {
				t.Fatalf("category %q classification = %+v", tc.category, got)
			}
			if tc.category == "insufficient_quota" && got.Presentation != seam.PresentationUserAction {
				t.Fatalf("quota hold did not require account action: %+v", got)
			}
		})
	}
}

func TestAnthropic429CauseSurvivesWireAndClassification(t *testing.T) {
	for _, tc := range []struct {
		name, category string
		retryAfter     *int64
		code           seam.Code
		retry          seam.Retryability
		message        string
	}{
		{"spend cap", "enforced_spend_limit_reached", nil, seam.CodeProviderRejected, seam.RetryExplicitPolicyOnly, "monthly API spend limit"},
		{"temporary", "rate_limit_error", ptrInt64(2000), seam.CodeRateLimited, seam.RetrySafeAfterBackoff, "limited this request"},
		{"unknown", "", nil, seam.CodeProviderRejected, seam.RetryCauseDependent, "cannot confirm"},
		{"contradictory spend", "enforced_spend_limit_reached", ptrInt64(2000), seam.CodeProviderRejected, seam.RetryCauseDependent, "cannot confirm"},
		{"missing rate hint", "rate_limit_error", nil, seam.CodeProviderRejected, seam.RetryCauseDependent, "cannot confirm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(seam.Evidence{Source: "anthropic.messages", ProviderStatus: "429", ProviderErrorCode: tc.category, RetryAfterMS: tc.retryAfter})
			if err != nil {
				t.Fatal(err)
			}
			var row seam.Evidence
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			got := Classify(context.Background(), seam.ClassificationEvidence{Phase: seam.PhaseProvider,
				Outcome: seam.OutcomeFailed, Binding: &seam.BindingCoordinate{RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"},
				Evidence: []seam.Evidence{row}})
			if got.Code != tc.code || got.Retryability != tc.retry || !strings.Contains(got.Message, tc.message) {
				t.Fatalf("classification = %+v", got)
			}
			if tc.name == "spend cap" && got.Presentation != seam.PresentationUserAction {
				t.Fatalf("spend cap did not require user action: %+v", got)
			}
		})
	}
}

func ptrInt64(value int64) *int64 { return &value }

func TestHTTP503RemainsProviderRejection(t *testing.T) {
	for _, source := range []string{"anthropic.messages", "openai.responses", "gemini.generateContent", "ollama.chat"} {
		t.Run(source, func(t *testing.T) {
			delay := int64(4000)
			got := Classify(context.Background(), seam.ClassificationEvidence{
				Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
				Evidence: []seam.Evidence{{Source: source, ProviderStatus: "503", RetryAfterMS: &delay}},
			})
			if got.Code != seam.CodeProviderRejected || got.Retryability != seam.RetryCauseDependent {
				t.Fatalf("503 was treated as safe rate-limit retry: %+v", got)
			}
			if got.UnderlyingCause.ProviderStatus != "503" || got.UnderlyingCause.RetryAfterMS == nil || *got.UnderlyingCause.RetryAfterMS != delay {
				t.Fatalf("503 evidence lost: %+v", got.UnderlyingCause)
			}
		})
	}
}

func TestUnknownSourceCannotAuthorizeRateLimit(t *testing.T) {
	got := Classify(context.Background(), seam.ClassificationEvidence{
		Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
		Evidence: []seam.Evidence{{Source: "unqualified", ProviderStatus: "429"}},
	})
	if got.Code != seam.CodeProviderRejected {
		t.Fatalf("unknown source authorized rate-limit classification: %+v", got)
	}
}
