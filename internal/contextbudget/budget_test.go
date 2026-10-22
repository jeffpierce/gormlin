package contextbudget

import "testing"

func TestUsablePolicyBoundaries(t *testing.T) {
	b := New(1000, 100)
	if !b.Viable || b.UsableTokens != 900 {
		t.Fatalf("budget=%+v", b)
	}
	p := DefaultPolicy
	if p.ControlledRecommended(b, 809) {
		t.Fatal("warning fired below 90%")
	}
	if !p.ControlledRecommended(b, 810) {
		t.Fatal("warning did not fire at 90%")
	}
	if p.AutoSummarize(b, 900) {
		t.Fatal("auto-summary fired at exactly 100%")
	}
	if !p.AutoSummarize(b, 901) {
		t.Fatal("auto-summary did not fire above 100%")
	}
}

func TestUnknownAndNonViableBudgetsStayUnknown(t *testing.T) {
	for _, b := range []Budget{New(0, 0), New(100, 100), New(100, 101), New(100, -1)} {
		if b.Viable {
			t.Fatalf("unexpected viable budget: %+v", b)
		}
		if _, ok := b.Percent(1); ok {
			t.Fatalf("unknown percentage for %+v", b)
		}
		if DefaultPolicy.AutoSummarize(b, 1000) || DefaultPolicy.ControlledRecommended(b, 1000) {
			t.Fatalf("policy triggered on %+v", b)
		}
	}
}

func TestReserveCombinesExplicitDefaultAndReplyMaximum(t *testing.T) {
	if got := DefaultPolicy.Reserve(1_000_000, 20_000); got != 148_000 {
		t.Fatalf("reserve=%d", got)
	}
	if got := DefaultPolicy.Reserve(1_000_000, 200_000); got != 200_000 {
		t.Fatalf("reply max did not raise reserve: %d", got)
	}
	// Jeff's ruling (2026-10-21): no window may leave automatic compaction
	// without a budget. A small window keeps half usable and says so; large
	// windows keep the historical arithmetic exactly (922k -> 781,800 usable).
	if b := DefaultPolicy.ForWindow(10_000, 1_000); !b.Viable || b.UsableTokens != 5_000 || !b.ReserveCapped {
		t.Fatalf("small window lost its usable budget or its label: %+v", b)
	}
	for window, usable := range map[int64]int64{922_000: 781_800, 200_000: 132_000, 131_072: 69_964} {
		if b := DefaultPolicy.ForWindow(window, 8_192); b.UsableTokens != usable || b.ReserveCapped {
			t.Fatalf("window %d changed: %+v", window, b)
		}
	}
}

func TestEstimateStampKeepsEstimateProvenanceExplicit(t *testing.T) {
	b := New(1000, 100)
	stamp := DefaultPolicy.EstimateStamp(b, 810)
	if stamp != "ctx estimate 90.0% usable (estimated input 810 / usable 900) · CONTROLLED COMPACTION RECOMMENDED" {
		t.Fatalf("unexpected estimate stamp: %s", stamp)
	}
}
