package message

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A refusal without a token count halves the summary's estimate ratio, and with
// it WindowTokens. The output reserve stays in provider tokens, so a parked
// summary must still load and resume when the shrunken window is no larger than
// the reserve: the finished first piece is never summarized again.
func TestParkedSummaryKeepsProgressAfterRatioShrinks(t *testing.T) {
	refused := func() *seam.DispatchOutcome {
		failure := seam.NewContextOverflowError("test", seam.ContextOverflow{}, "too long")
		return &seam.DispatchOutcome{Failure: &failure}
	}
	capped := func() *seam.DispatchOutcome { return &seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens} }
	for _, tc := range []struct {
		name          string
		second, third func() *seam.DispatchOutcome
		retry         bool
	}{
		{"refused twice", refused, refused, false},
		{"refused once after an output cap", capped, refused, true},
	} {
		for _, window := range []int64{16384, 65536, 131072, 200000} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, window), func(t *testing.T) {
				outer := joinOuter()
				line := "Operator request 1: keep the brief honest, piece by piece. "
				outer.History.Entries[0].Input.Blocks[0].Text = strings.Repeat(line, int(window)*10/len(line))
				r, preps := parkedReplies(t, outer, fixedWindow(window), 0, func(n int, _ seam.DispatchRequest) *seam.DispatchOutcome {
					switch n {
					case 2:
						return tc.second()
					case 3:
						return tc.third()
					}
					return nil
				})
				if r.err != nil || len(preps) < 4 {
					t.Fatalf("run: %d requests, err %v", len(preps), r.err)
				}
				p, checkpoint := r.parks[3], preps[3].Checkpoint
				t.Logf("parked: offset=%d scale=%.3f window=%d provider_window=%d reserve=%d pending_reserve=%d",
					p.SourceOffset, p.EstimateScale, p.WindowTokens, p.ProviderWindowTokens, p.OutputTokens, p.PendingOutputTokens)
				if p.ChunkIndex != 1 || p.SourceOffset == 0 || p.RetryPending != tc.retry {
					t.Fatalf("the fourth request is not the second piece's cut request: %+v", p)
				}
				state, err := decodePolicyCheckpoint(checkpoint)
				if err != nil || state.Summary == nil {
					t.Fatalf("parked summary thrown away: %v, err %v", state.summaryDiscarded, err)
				}
				cursor, sent, store, err := resumeDecoded(t, checkpoint, r.outer)
				checkSentOnce(t, tc.name, cursor, sent, store, err)

				// A cursor without a budget version keeps its one window.
				old, err := decodePolicyCheckpoint(tamperedCheckpoint(t, checkpoint, func(c *policySummaryCursor) {
					c.BudgetVersion, c.ProviderWindowTokens = "", 0
				}))
				if err != nil || (old.Summary != nil) != (p.PendingOutputTokens < p.WindowTokens) {
					t.Fatalf("older cursor: kept %v, discarded %v, err %v", old.Summary != nil, old.summaryDiscarded, err)
				}
			})
		}
	}
}
