package usage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMoneyPolicyScopeGapSerializesNoAttemptSamples(t *testing.T) {
	gaps := make(map[string]*moneyPolicyGapCount)
	addMoneyPolicyGap(gaps, "not_metered_api", "")
	encoded, err := json.Marshal(finishMoneyPolicyGapsSorted(gaps))
	if err != nil {
		t.Fatal(err)
	}
	var got []seam.MoneyPolicyGap
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Reason != "not_metered_api" || got[0].AttemptCount != 0 {
		t.Fatalf("scope-level gap invented an attempt: %+v", got)
	}
	if got[0].SampleAttemptIDs == nil || len(got[0].SampleAttemptIDs) != 0 ||
		!strings.Contains(string(encoded), `"sample_attempt_ids":[]`) {
		t.Fatalf("empty sample IDs must encode as an empty array: %s", encoded)
	}
}
