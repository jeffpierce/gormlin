package anthropic

import (
	"net/http"
	"testing"
)

// An API-key response carries no unified family: no allowance, not a clean one.
func TestReadAllowanceAbsentIsNil(t *testing.T) {
	if got := readAllowance(http.Header{"Anthropic-Ratelimit-Requests-Remaining": {"9"}}); got != nil {
		t.Fatalf("allowance = %+v, want nil", got)
	}
}

// An overage-claimed response omits the 5h/7d windows; they stay unreported
// rather than reading 0%, and no overage is suspected on unmeasured windows.
func TestReadAllowanceOverageWithoutWindows(t *testing.T) {
	h := http.Header{}
	h.Set(hdrClaim, "overage")
	h.Set(hdrOverageInUse, "true")
	got := readAllowance(h)
	if got == nil || got.FiveHour != nil || got.SevenDay != nil || !got.OverageBilled || got.SuspectedOverage {
		t.Fatalf("allowance = %+v", got)
	}
}

func TestReadAllowanceSuspectedOverage(t *testing.T) {
	h := http.Header{}
	h.Set(hdrClaim, "overage")
	h.Set(hdrFiveHUtil, "0.12")
	h.Set(hdrSevenDUtil, "0.30")
	h.Set(hdrFiveHReset, "1893456000")
	got := readAllowance(h)
	if got == nil || !got.SuspectedOverage || got.FiveHour.ResetsAt == nil || got.SevenDay.ResetsAt != nil {
		t.Fatalf("allowance = %+v", got)
	}
}
