package message

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func digestFixtureRequest(instruction string) seam.DispatchRequest {
	return seam.DispatchRequest{Purpose: "context_compaction", ContextSummaryRetry: true, MaxTokens: 512,
		ContextPreparationInstructions: instruction}
}

func hexDigest(t *testing.T, version string, req seam.DispatchRequest) string {
	t.Helper()
	sum, err := PendingRequestDigest(version, req)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(sum[:])
}

func TestPendingDigestV2BindsInstruction(t *testing.T) {
	full := digestFixtureRequest(contextSummaryInstruction)
	compact := digestFixtureRequest(contextbrief.CompactSummaryInstruction)
	if hexDigest(t, PendingDigestV2, full) == hexDigest(t, PendingDigestV2, compact) {
		t.Fatal("v2 digest ignores the instruction: full and compact collide")
	}
	if hexDigest(t, PendingDigestV2, full) == hexDigest(t, PendingDigestV2, digestFixtureRequest("some other prompt")) {
		t.Fatal("v2 digest ignores an unknown instruction")
	}
	if hexDigest(t, PendingDigestV2, full) != hexDigest(t, PendingDigestV2, digestFixtureRequest(contextSummaryInstruction)) {
		t.Fatal("v2 digest is not deterministic")
	}
	// The captured request alone cannot tell them apart; that was the defect.
	if hexDigest(t, "", full) != hexDigest(t, "", compact) {
		t.Fatal("legacy digest unexpectedly covers the instruction")
	}
	if hexDigest(t, PendingDigestV2, full) == hexDigest(t, "", full) {
		t.Fatal("v2 digest equals the legacy digest")
	}
}

// legacyDigestGolden was computed from the pre-PendingDigestV2 code path
// (sha256 of json.Marshal(capturePolicyRequest(req))) for this fixture.
const legacyDigestGolden = "9259fc3325ec785f6f9e8f04c340db505df7df9598600ab11ce8abd544db0a7f"

func TestLegacyPendingDigestUnchanged(t *testing.T) {
	req := digestFixtureRequest(contextSummaryInstruction)
	raw, err := json.Marshal(capturePolicyRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(raw)
	if got := hexDigest(t, "", req); got != hex.EncodeToString(want[:]) || got != legacyDigestGolden {
		t.Fatalf("legacy digest %s, direct %x, golden %s", got, want, legacyDigestGolden)
	}
	cursor := policySummaryCursor{PendingRequestDigest: legacyDigestGolden}
	if !cursor.pendingRequestMatches(req) || !matchesSummaryPendingDigest(cursor, req) {
		t.Fatal("cursor with absent digest version no longer validates as legacy")
	}
	// A legacy cursor still cannot tell instructions apart: unchanged behaviour.
	if !cursor.pendingRequestMatches(digestFixtureRequest(contextbrief.CompactSummaryInstruction)) {
		t.Fatal("legacy cursor became instruction-bound")
	}
}

func TestPendingDigestVersionField(t *testing.T) {
	raw, err := json.Marshal(policySummaryCursor{})
	if err != nil || strings.Contains(string(raw), "pending_digest_version") {
		t.Fatalf("absent version must be omitted: %s %v", raw, err)
	}
	req := digestFixtureRequest(contextbrief.CompactSummaryInstruction)
	in := policySummaryCursor{PendingDigestVersion: PendingDigestV2, PendingRequestDigest: hexDigest(t, PendingDigestV2, req)}
	raw, err = json.Marshal(in)
	if err != nil || !strings.Contains(string(raw), `"pending_digest_version":"pending-v2"`) {
		t.Fatalf("version not serialized: %s %v", raw, err)
	}
	var out policySummaryCursor
	if err := json.Unmarshal(raw, &out); err != nil || out.PendingDigestVersion != PendingDigestV2 || !out.pendingRequestMatches(req) {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	if out.pendingRequestMatches(digestFixtureRequest(contextSummaryInstruction)) {
		t.Fatal("v2 cursor accepted a swapped instruction")
	}
	var legacy policySummaryCursor
	if err := json.Unmarshal([]byte(`{"pending_request_digest":"`+hexDigest(t, "", req)+`"}`), &legacy); err != nil ||
		legacy.PendingDigestVersion != "" || !legacy.pendingRequestMatches(req) {
		t.Fatalf("absent field must read as legacy: %+v %v", legacy, err)
	}
}

func TestPendingDigestUnknownVersionRefused(t *testing.T) {
	req := digestFixtureRequest(contextSummaryInstruction)
	if _, err := PendingRequestDigest("pending-v99", req); err == nil {
		t.Fatal("unknown digest version produced a digest")
	}
	cursor := policySummaryCursor{PendingDigestVersion: "pending-v99", PendingRequestDigest: hexDigest(t, "", req)}
	if cursor.pendingRequestMatches(req) {
		t.Fatal("unknown digest version fell back to legacy")
	}
}
