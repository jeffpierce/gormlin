package bridge

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cause_type is additive and closed: a value must come from seam's vocabulary or
// the field must be absent. A code that covers several different refusals must
// not be given one, because that would assert a refusal the host never decided.
func TestRefusalForCodeIsClosedAndOmitsAmbiguousCodes(t *testing.T) {
	for code, cause := range refusalByCode {
		if !cause.Valid() {
			t.Fatalf("code %q maps to unregistered cause %q", code, cause)
		}
	}
	for _, code := range []seam.Code{seam.CodeRouteUnavailable, seam.CodeProtocolUnqualified, seam.CodeConfigConflict,
		seam.CodeProviderRejected, seam.CodeConfigInvalid, seam.CodeDAGInvalid, seam.CodeJobInvalid} {
		if got := refusalForCode(code); got != seam.RefusalUnclassified {
			t.Fatalf("code %q covers several refusals but classified as %q", code, got)
		}
	}
	for code, want := range map[seam.Code]seam.RefusalCause{
		seam.CodeBridgeUnknownSchema:   seam.RefusalUnknownSchema,
		seam.CodeAdmissionQueueFull:    seam.RefusalQueueFull,
		seam.CodeGenerationStale:       seam.RefusalGenerationStale,
		seam.CodeCommitConflict:        seam.RefusalRevisionConflict,
		seam.CodeCredentialUnavailable: seam.RefusalCredentialUnavailable,
		seam.CodeAuthRejected:          seam.RefusalAuthRejected,
		seam.CodeRateLimited:           seam.RefusalRateLimited,
		seam.CodeCancelled:             seam.RefusalCancelled,
	} {
		if got := refusalForCode(code); got != want {
			t.Fatalf("code %q classified as %q, want %q", code, got, want)
		}
	}
	if got := refusalForCode(seam.Code("ERR-NOT-A-CODE")); got != seam.RefusalUnclassified {
		t.Fatalf("unknown code classified as %q", got)
	}
}

// An unclassified refusal leaves cause_type off the wire entirely; a classified
// one carries exactly the vocabulary value.
func TestBridgeErrorReplyCauseSerialization(t *testing.T) {
	seen := Envelope{Kind: KindCommand, SchemaVersion: "gormlin.message.send.v1", CorrelationID: "corr-1"}
	_, payload := ErrorReplyCause("corr-1", seam.CodeAdmissionQueueFull, "admission lane at capacity", seam.RefusalQueueFull, seen)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal classified reply: %v", err)
	}
	var classified struct {
		Payload struct {
			CauseType string `json:"cause_type"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &classified); err != nil {
		t.Fatalf("decode classified reply: %v", err)
	}
	if classified.Payload.CauseType != string(seam.RefusalQueueFull) {
		t.Fatalf("cause_type = %q, want %q", classified.Payload.CauseType, seam.RefusalQueueFull)
	}
	_, plain := ErrorReplyCause("corr-2", seam.CodeRouteUnavailable, "unavailable", seam.RefusalCause("made-up-value"), seen)
	rawPlain, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal unclassified reply: %v", err)
	}
	var fields struct {
		Payload map[string]json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(rawPlain, &fields); err != nil {
		t.Fatalf("decode unclassified reply: %v", err)
	}
	if _, present := fields.Payload["cause_type"]; present {
		t.Fatalf("an unregistered cause reached the wire: %s", rawPlain)
	}
}
