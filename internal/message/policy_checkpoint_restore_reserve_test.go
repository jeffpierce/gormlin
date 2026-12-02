package message

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A summary cursor must carry the reserve its canonical request sent. Capture
// copies request.MaxTokens into the cursor (policy_checkpoint_capture.go:58), so
// a cursor whose effective reserve is another value that its park kind's table
// still allows must be refused at decode, before any provider call.

func canonicalMaxTokens(t *testing.T, checkpoint seam.PolicyParkCheckpoint) int64 {
	t.Helper()
	var state policyCheckpointState
	if err := json.Unmarshal(checkpoint.State, &state); err != nil {
		t.Fatal(err)
	}
	return state.Canonical.MaxTokens
}

func TestDecodeRefusesCursorReserveThatDiffersFromCanonicalRequest(t *testing.T) {
	for _, tc := range []struct {
		kind string
		parkKindCase
		tamper func(*policySummaryCursor) // moves the reserve to another value the kind's table allows
	}{
		// Reviewer's probe: compact fallback park, cursor reserve 2048, canonical request 1024.
		{"compact fallback (reviewer probe)", parkKindCase{window: fixedWindow(4096), capped: fullCapsAfterFirst, match: compactRetry},
			func(c *policySummaryCursor) { c.PendingOutputTokens = 2048 }},
		// Full first attempt: P == O, so move both.
		{"full first attempt", parkKindCase{window: fixedWindow(8192), capped: nthCapped(2), match: laterFullFirst},
			func(c *policySummaryCursor) { c.OutputTokens /= 2; c.PendingOutputTokens = c.OutputTokens }},
		// Full retry: P == larger(W, O); pick another O and its own larger().
		{"full retry", parkKindCase{window: fixedWindow(8192), capped: nthCapped(2), match: fullRetry},
			func(c *policySummaryCursor) {
				c.OutputTokens /= 2
				next, err := largerContextSummaryOutputReserve(c.ProviderWindowTokens, c.OutputTokens)
				if err != nil {
					t.Fatalf("test setup: no larger reserve: %v", err)
				}
				c.PendingOutputTokens = next
			}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r, preps := parkedRun(t, tc.window, tc.out, tc.capped)
			checkpoint := preps[parkOf(t, r, tc.match)].Checkpoint
			canonical := canonicalMaxTokens(t, checkpoint)
			if _, err := decodePolicyCheckpoint(checkpoint); err != nil {
				t.Fatalf("untampered park must decode: %v", err)
			}
			var tampered int64
			bad := tamperedCheckpoint(t, checkpoint, func(c *policySummaryCursor) {
				tc.tamper(c)
				tampered = c.pendingOutputTokens()
			})
			if tampered == canonical {
				t.Fatalf("test setup: tampered reserve %d equals the canonical request's", tampered)
			}
			_, err := decodePolicyCheckpoint(bad)
			t.Logf("canonical request reserve %d, cursor reserve %d -> %v", canonical, tampered, err)
			if err == nil || !strings.Contains(err.Error(), "does not match the canonical request max_tokens") {
				t.Fatalf("want a refusal of the reserve/max_tokens mismatch, decode returned %v", err)
			}
		})
	}
}
