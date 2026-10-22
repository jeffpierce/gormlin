package main

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This observes production registry/handler, config, retained discovery and
// conversation journal paths. Discovery is controlled; no provider generation
// adapter or executor exists, so this does not claim packaged/far-side proof.
func TestObserveChildRouteRefreshThroughProductionHandler(t *testing.T) {
	f := newChildRouteObserver(t)
	selected := f.parent.SelectedRouteModel.RouteModelIntent
	firstObservation := selected.ObservationID
	newObservation := f.refresh()
	if newObservation == firstObservation {
		t.Fatal("controlled discovery did not advance")
	}
	child, err := f.spawn("explicit-child", &selected, "Controlled child input")
	if err != nil {
		t.Fatal(err)
	}
	if child.RouteModel == nil || child.RouteModel.ObservationID != newObservation || child.WorkOriginID == "" {
		t.Fatalf("child did not retain refreshed observation: %+v", child)
	}
	f.refresh()
	replay, err := f.spawn("explicit-child", &selected, "Controlled child input")
	if err != nil || replay.WorkOriginID != child.WorkOriginID || replay.RouteModel.ObservationID != newObservation {
		t.Fatalf("replay changed admission/provenance: %+v %v", replay, err)
	}
	if _, err = f.spawn("explicit-child", &selected, "Changed child intent"); err == nil {
		t.Fatal("same command accepted changed input")
	}
	changed := selected
	changed.VendorModelID = "another-model"
	if _, err = f.spawn("explicit-child", &changed, "Controlled child input"); err == nil {
		t.Fatal("same command accepted another model")
	}
	unlisted := f.selection()
	unlisted.VendorModelID = "future-not-listed"
	missing, err := f.spawn("unlisted-child", &unlisted, "Explicit unlisted child")
	if err != nil || missing.RouteModel == nil || missing.RouteModel.ObservationProvenance != seam.RouteModelObservationUnavailable || missing.RouteModel.CredentialGeneration != 0 {
		t.Fatalf("missing inventory became eligibility or invented generation: %+v %v", missing, err)
	}
	producer, _, parent, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if parent.SelectedRouteModel.ObservationID != firstObservation {
		t.Fatal("qualifying the child mutated the accepted parent")
	}
	execution, err := f.store.ReadWorkExecution(f.ctx, producer, child.WorkOriginID)
	if err != nil || execution.Enrollment.Command.ParentRouteModel.ObservationID != firstObservation {
		t.Fatalf("parent return provenance was not retained: %+v %v", execution, err)
	}
	t.Logf("parent_operation=%s original_observation=%s child_origin=%s child_observation=%s exact_replay=true changed_intent=conflict unavailable_inventory=admitted provider_generation_calls=0",
		parent.OperationID, firstObservation, child.WorkOriginID, newObservation)
}

func TestObserveChildAndParentWakeAcrossConfigurationRefresh(t *testing.T) {
	f := newChildRouteObserver(t)
	old := *f.parent.SelectedRouteModel
	level := "high"
	receipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-config-advance", ExpectedRevision: 1,
		Source: "observer", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{ThinkingLevel: &level}}})
	if err != nil || receipt.Outcome != "applied" {
		t.Fatalf("advance settings: %+v %v", receipt, err)
	}
	f.activate()
	snapshot, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.spawn("inherited-after-refresh", nil, "Inherited stable target after settings change")
	if err != nil {
		t.Fatal(err)
	}
	if child.RouteModel.ConfigurationRevision != snapshot.Revision || child.RouteModel.VendorModelID != old.VendorModelID {
		t.Fatalf("inherited choice did not resolve current host facts: %+v", child)
	}
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID,
		ProducerRevision: 1, Target: child.Child, ExpectedConfigRevision: snapshot.Revision})
	if err != nil {
		t.Fatal(err)
	}
	wake, err := f.store.AdmitWake(f.ctx, producer, seam.WakeCreateCommand{CommandID: "observer-parent-wake", ProducerRevision: 1,
		Source: child.Source, Destination: child.Source, RouteModel: &old, ExpectedConfigRevision: snapshot.Revision,
		Input: seam.TextContent("Controlled result wake using historical parent choice")})
	if err != nil {
		t.Fatal(err)
	}
	if wake.RouteModel.ConfigurationRevision != old.ConfigurationRevision || wake.ConfigRevision != snapshot.Revision {
		t.Fatalf("wake lost historical provenance/current admission distinction: %+v", wake)
	}
	// Exact tool replay is resolved from its immutable admission even after the
	// route's latest inventory and runtime facts have advanced again.
	f.refresh()
	replay, err := f.spawn("inherited-after-refresh", nil, "Inherited stable target after settings change")
	if err != nil || replay.WorkOriginID != child.WorkOriginID {
		t.Fatalf("replay after refresh: %+v %v", replay, err)
	}
	t.Logf("accepted_parent_revision=%d child_revision=%d child_origin=%s plan=%s wake=%s stored_parent_revision=%d provider_generation_calls=0",
		old.ConfigurationRevision, child.ConfigRevision, child.WorkOriginID, plan.CommandID, wake.WorkOriginID, wake.RouteModel.ConfigurationRevision)
}
