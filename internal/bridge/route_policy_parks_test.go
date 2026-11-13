package bridge

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyParkRulingFake struct {
	got chan seam.PolicyParkRulingCommand
}

func (f policyParkRulingFake) RulePolicyPark(_ context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	f.got <- command
	return seam.PolicyParkRulingReceipt{CommandID: command.CommandID, ParkID: command.ParkID, Action: command.Action, State: "pending"}, nil
}

// The Board's ruling card raises whichever ceiling held the turn. This is the
// raise it sends for an estimated-money ceiling: the route hands it to the
// ruling authority unchanged, and still refuses a raise naming two ceilings.
func TestPolicyParkRaiseCarriesEstimatedMoneyCeiling(t *testing.T) {
	money := map[string]any{
		"policy_id": "money-rule", "enabled": true, "limit_amount": "25.50", "currency": "USD",
		"window_start": "2026-11-01T00:00:00Z", "window_end": "2026-12-01T00:00:00Z",
		"scope": map[string]any{"account_id": "account", "route_instance_id": "route", "billing_lane_id": "lane", "intended_class": "metered_api"},
	}
	got := make(chan seam.PolicyParkRulingCommand, 2)
	page := &fakePageChannel{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	router := &Router{ch: page, log: slog.Default()}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "operator"}, Lanes: lanes, PolicyParkRulings: policyParkRulingFake{got: got}}

	router.handle(string(KindCommand), rawEnvelope(t, SchemaPolicyParkRule, "raise-money", map[string]any{
		"schema_version": SchemaPolicyParkRule, "command_id": "command-money", "park_id": "park", "action": "raise",
		"raise": map[string]any{"money_limit": money}, "observed_config_revision": 7,
	}), deps)
	select {
	case command := <-got:
		raise := command.Raise
		if raise == nil || raise.MoneyLimit == nil || raise.MoneyLimit.LimitAmount != "25.50" || raise.MoneyLimit.Currency != "USD" ||
			raise.RequestLimit != nil || raise.TimeLimit != nil || command.ObservedConfigRevision != 7 {
			t.Fatalf("money raise reached the authority as %+v", command)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("money raise did not reach the ruling authority; page saw %#v", page.snapshot())
	}
	waitForPosts(t, page, 1)

	router.handle(string(KindCommand), rawEnvelope(t, SchemaPolicyParkRule, "raise-two", map[string]any{
		"schema_version": SchemaPolicyParkRule, "command_id": "command-two", "park_id": "park", "action": "raise",
		"raise": map[string]any{"money_limit": money, "request_limit": map[string]any{"policy_id": "count-rule"}},
	}), deps)
	waitForPosts(t, page, 2)
	refused, ok := page.snapshot()[1].payload.(errorPayload)
	if !ok || refused.SchemaVersion != SchemaBridgeError || refused.Error.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("two-ceiling raise reply = %#v", page.snapshot()[1].payload)
	}
	select {
	case command := <-got:
		t.Fatalf("two-ceiling raise reached the authority: %+v", command)
	default:
	}
}
