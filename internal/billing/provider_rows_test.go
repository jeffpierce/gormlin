package billing

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This protects the documented currency-unit boundary, not a live import claim.
func TestProviderAmountUnitsAndWorkspaceScope(t *testing.T) {
	openai := seam.BillingSourceConfig{VendorID: "VENDOR-OPENAI"}
	row, include, err := parseResult(openai, json.RawMessage(`{"object":"organization.costs.result","amount":{"value":1e-7,"currency":"usd"},"project_id":"p"}`))
	if err != nil || !include || row.Money.Amount != "0.0000001" || row.Money.Currency != "USD" {
		t.Fatalf("numeric currency units changed: %+v include=%v err=%v", row, include, err)
	}
	anthropic := seam.BillingSourceConfig{VendorID: "VENDOR-ANTHROPIC"}
	row, include, err = parseResult(anthropic, json.RawMessage(`{"amount":"123.78912","currency":"USD","workspace_id":null}`))
	if err != nil || !include || row.Money.Amount != "1.2378912" {
		t.Fatalf("decimal cents conversion changed: %+v include=%v err=%v", row, include, err)
	}
	if workspace, present := row.Dimensions["workspace_id"]; !present || workspace != "" {
		t.Fatal("the documented null default workspace lost its distinct presence")
	}
	anthropic.WorkspaceIDs = []string{"requested-workspace"}
	_, include, err = parseResult(anthropic, json.RawMessage(`{"amount":"1","currency":"USD","workspace_id":null}`))
	if err != nil || include {
		t.Fatal("default workspace was included in a different explicit workspace")
	}
	if _, _, err = parseResult(anthropic, json.RawMessage(`{"amount":"1","currency":"USD"}`)); err == nil {
		t.Fatal("absent workspace dimension qualified an explicit workspace filter")
	}
	negative, err := NormalizeAmount("-2.5E-2", false)
	if err != nil || negative != "-0.025" {
		t.Fatalf("signed credit lost exactness: %q %v", negative, err)
	}
}
