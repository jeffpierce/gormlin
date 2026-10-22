package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxNextTurnPreservesConcretePendingSelection(t *testing.T) {
	sonnet := inboxSelectionFixture("sonnet-worker")
	qwen := inboxSelectionFixture("qwen-default")
	legacy := seam.BindingIntent{ModelBindingID: "legacy-binding", AccountID: "legacy-account", RouteInstanceID: "legacy-route",
		RouteTypeID: "codex", VendorModelID: "legacy-model", ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "legacy-payer"}
	cases := []struct {
		name       string
		cmd        seam.SendCommand
		choice     seam.ConversationModelChoice
		wantSource string
		preserved  bool
		wantRoute  *seam.RouteModelIntent
		wantBind   seam.OpaqueID
	}{
		{name: "pending route survives derived global default", cmd: seam.SendCommand{RouteModel: &sonnet, ModelBindingID: legacy.ModelBindingID, ExpectedBinding: &legacy},
			choice: seam.ConversationModelChoice{Source: "global_default", RouteModel: &qwen}, wantSource: "pending_route", preserved: true, wantRoute: &sonnet},
		{name: "saved operator route overrides pending route", cmd: seam.SendCommand{RouteModel: &sonnet},
			choice: seam.ConversationModelChoice{Source: "saved", RouteModel: &qwen}, wantSource: "saved", preserved: true, wantRoute: &qwen},
		{name: "legacy binding survives derived default", cmd: seam.SendCommand{ModelBindingID: legacy.ModelBindingID, ExpectedBinding: &legacy},
			choice: seam.ConversationModelChoice{Source: "global_default", RouteModel: &qwen}, wantSource: "pending_binding", preserved: true, wantBind: legacy.ModelBindingID},
		{name: "derived default supplies an empty send", cmd: seam.SendCommand{},
			choice: seam.ConversationModelChoice{Source: "global_default", RouteModel: &qwen}, wantSource: "defaultsource", wantRoute: &qwen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, _, preserved := selectInboxModelChoice(&tc.cmd, tc.choice)
			if source != tc.wantSource || preserved != tc.preserved || tc.cmd.RouteModel == nil && tc.wantRoute != nil ||
				tc.cmd.RouteModel != nil && (tc.wantRoute == nil || *tc.cmd.RouteModel != *tc.wantRoute) || tc.cmd.ModelBindingID != tc.wantBind {
				t.Fatalf("selection source=%q route=%+v binding=%q", source, tc.cmd.RouteModel, tc.cmd.ModelBindingID)
			}
			if tc.wantSource == "saved" && (tc.cmd.ModelBindingID != "" || tc.cmd.ExpectedBinding != nil) {
				t.Fatalf("saved operator choice left legacy binding in command: %+v", tc.cmd)
			}
		})
	}
}

func inboxSelectionFixture(model string) seam.RouteModelIntent {
	return seam.RouteModelIntent{AccountID: seam.OpaqueID("account-" + model), RouteInstanceID: seam.OpaqueID("route-" + model),
		RouteTypeID: "anthropic", CredentialReference: seam.CredentialReferenceID("credential-" + model), BillingLaneID: seam.OpaqueID("payer-" + model),
		VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: seam.OpaqueID("observation-" + model)}
}
