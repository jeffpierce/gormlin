package outcome

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnthropicHTTPRejectionPresentation(t *testing.T) {
	ev := seam.ClassificationEvidence{Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
		Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "400"}}}
	got := presentationMessage(seam.CodeProviderRejected, ev, "fallback")
	if !strings.Contains(got, "HTTP 400") {
		t.Fatalf("missing observed status: %q", got)
	}
}

func TestOpenAIHTTPRejectionPresentation(t *testing.T) {
	ev := seam.ClassificationEvidence{Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
		Binding:  &seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-API-HTTP"},
		Evidence: []seam.Evidence{{Source: "openai.chat.completions", ProviderStatus: "400"}}}
	got := presentationMessage(seam.CodeProviderRejected, ev, "fallback")
	if !strings.Contains(got, "OpenAI rejected this request (HTTP 400)") {
		t.Fatalf("missing observed provider rejection: %q", got)
	}
}

func TestOllamaExactModelNotFoundPresentationUsesSelectedBinding(t *testing.T) {
	ev := seam.ClassificationEvidence{Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
		Binding:  &seam.BindingCoordinate{RouteTypeID: "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY", VendorModelID: "chosen:cloud"},
		Cause:    &seam.UnderlyingCause{Source: "provider.ollama", Type: "model_not_found", ProviderStatus: "404"},
		Evidence: []seam.Evidence{{Source: "ollama.chat", ProviderStatus: "404", ProviderErrorCode: "model_not_found"}}}
	got := presentationMessage(seam.CodeProviderRejected, ev, "fallback")
	if got != "Model ID 'chosen:cloud' is invalid. Try a different name." {
		t.Fatalf("exact missing-model message = %q", got)
	}
}

func TestOllamaOtherNotFoundRemainsGeneric(t *testing.T) {
	for _, tc := range []struct {
		name    string
		binding *seam.BindingCoordinate
		cause   *seam.UnderlyingCause
	}{
		{name: "unknown ollama 404", binding: &seam.BindingCoordinate{RouteTypeID: "RT-OLLAMA-LOCAL-PROXY", VendorModelID: "chosen"}, cause: &seam.UnderlyingCause{Source: "provider.ollama", Type: "http_rejected"}},
		{name: "classification from another route", binding: &seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-API-HTTP", VendorModelID: "chosen"}, cause: &seam.UnderlyingCause{Source: "provider.ollama", Type: "model_not_found"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := presentationMessage(seam.CodeProviderRejected, seam.ClassificationEvidence{Phase: seam.PhaseProvider,
				Outcome: seam.OutcomeFailed, Binding: tc.binding, Cause: tc.cause,
				Evidence: []seam.Evidence{{Source: "ollama.chat", ProviderStatus: "404"}}}, "fallback")
			if !strings.Contains(got, "could not find the requested resource (HTTP 404)") {
				t.Fatalf("unknown rejection was overclassified: %q", got)
			}
		})
	}
}

func TestLocalOllamaUnqualifiedCloudStatusDoesNotInventRestartAdvice(t *testing.T) {
	cause := &seam.UnderlyingCause{Source: "seam.ProviderAdapter", Type: "dispatch_error", Message: "ollama: local_cloud_features_not_disabled"}
	evidence := seam.ClassificationEvidence{Phase: seam.PhaseProvider, Outcome: seam.OutcomeFailed,
		Binding: &seam.BindingCoordinate{RouteTypeID: "RT-OLLAMA-LOCAL-PROXY", VendorModelID: "qwen3:4b"}, Cause: cause}
	got := presentationMessage(seam.CodeProviderRejected, evidence, "fallback")
	if strings.Contains(got, "disable") || strings.Contains(got, "restart") || got != "Local Ollama could not complete this request. Check the selected model and provider setup in Admin." {
		t.Fatalf("unqualified status invented remediation: %q", got)
	}
	classified := Classify(nil, evidence)
	if classified.UnderlyingCause.Source != cause.Source || classified.UnderlyingCause.Type != cause.Type || classified.UnderlyingCause.Message != cause.Message {
		t.Fatalf("historical provider cause was not preserved: %#v", classified.UnderlyingCause)
	}
}
