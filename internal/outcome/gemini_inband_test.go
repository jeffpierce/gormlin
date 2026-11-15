package outcome

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGeminiInBandEvidenceKeepsOuterStatus(t *testing.T) {
	evidence := []seam.Evidence{{Source: "gemini.streamGenerateContent", ProviderStatus: "200"}}
	if !ObservedGeminiInBandResponse(evidence) || ObservedInferenceHTTPFailure(evidence) != 0 {
		t.Fatal("HTTP 200 was interpreted as an HTTP failure")
	}
	msg := presentationMessage(seam.CodeRateLimited, seam.ClassificationEvidence{Evidence: evidence}, "")
	if strings.Contains(msg, "429") {
		t.Fatalf("invented HTTP 429 in %q", msg)
	}
	if !strings.Contains(presentationMessage(seam.CodeRateLimited, seam.ClassificationEvidence{Evidence: []seam.Evidence{{Source: "gemini.generateContent", ProviderStatus: "429"}}}, ""), "HTTP 429") {
		t.Fatal("observed 429 was omitted")
	}
	failure := &seam.TypedError{Code: seam.CodeProviderRejected, UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: "stream_unavailable", ProviderStatus: "200"}}
	if !GeminiInBandTransient(failure) {
		t.Fatal("typed in-band server error not recognized")
	}
	failure.UnderlyingCause.Type = "stream_daily_quota_exhausted"
	if GeminiInBandTransient(failure) {
		t.Fatal("quota exhaustion was classified as a transient server error")
	}
	if ObservedGeminiInBandResponse(append(evidence, seam.Evidence{Source: "gemini.generateContent", ProviderStatus: "503"})) {
		t.Fatal("contradictory evidence was accepted")
	}
}
