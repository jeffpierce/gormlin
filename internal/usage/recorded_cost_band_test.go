package usage

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// A request priced in the higher band is written with its band and threshold,
// and reads back into the recorded cost with the same band and threshold.
func TestRecordedCostKeepsPriceBandThroughLine(t *testing.T) {
	amount, currency, band := "1.25", "USD", "long_context"
	threshold := int64(272000)
	s := &Store{log: slog.Default(), moneyValuator: func(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
		return seam.UsageValuationReply{Attempts: []seam.UsageAttemptValuation{{State: seam.UsageValuationEstimated,
			Estimate: &seam.PricingEstimate{Amount: &amount, Currency: &currency, Coverage: "complete",
				ContextBand: band, ContextThresholdTokens: &threshold}}}}, nil
	}}
	cost := s.costOf(context.Background(), seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: "attempt-band"}})
	if cost == nil || cost.ContextBand != band || cost.ContextThresholdTokens == nil || *cost.ContextThresholdTokens != 272000 {
		t.Fatalf("written cost = %+v", cost)
	}
	raw, err := json.Marshal(usagelog.Line{Kind: usagelog.KindRequest, Request: &usagelog.Request{Attempt: "attempt-band", Cost: cost}})
	if err != nil {
		t.Fatal(err)
	}
	var back usagelog.Line
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	rc := stateFromLine(back).view.RecordedCost
	if rc == nil || rc.Amount != amount || rc.ContextBand != band || rc.ContextThresholdTokens == nil || *rc.ContextThresholdTokens != 272000 {
		t.Fatalf("recorded cost after round trip = %+v", rc)
	}
}

// A line written before the band fields existed reads back exactly as before,
// and writing it again adds no band keys.
func TestOldCostLineWithoutBandReadsAsBefore(t *testing.T) {
	old := `{"kind":"request","time":"2026-01-01T00:00:00Z","attempt":"attempt-old","vendor":"anthropic","model":"m",` +
		`"cost":{"amount":"0.5","currency":"USD","coverage":"complete"}}`
	var line usagelog.Line
	if err := json.Unmarshal([]byte(old), &line); err != nil {
		t.Fatal(err)
	}
	rc := stateFromLine(line).view.RecordedCost
	if rc == nil || rc.Amount != "0.5" || rc.Currency != "USD" || rc.Coverage != "complete" || rc.ContextBand != "" || rc.ContextThresholdTokens != nil {
		t.Fatalf("old recorded cost = %+v", rc)
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "context_") {
		t.Fatalf("old line written with band keys: %s", raw)
	}
}
