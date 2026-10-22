package main

// palace_agent_tools_test.go — W-native; no quarry provenance. Targeted
// regression cover for the two composition-root registrars this step added
// (palace_recall.go, palace_maintenance.go) and for the one trap they exist to
// avoid.
//
// THE TRAP: palaceRecallWiring.Service is a *palacestore.RecallService, a concrete
// pointer. Assigning a nil one into the seam INTERFACE that FamilyDeps.Recall and
// the registrar take produces a non-nil interface holding a nil pointer, and then
// MountFamilies reports palace_recall available and the first tools/call panics
// instead of the face reporting the family unavailable. toolface.go's familyDeps
// already documents that hazard for four other fields; this pins it for the two
// new ones.
//
// It asserts nothing about what the tools DO — internal/tools/palacerecall and
// internal/tools/palacemaintenance cover that at the value level — only which
// families a host's agent registry can actually call.

import (
	"context"
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacemaintenance "github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	toolspalacerecall "github.com/jeffpierce/gormlin/internal/tools/palacerecall"
)

type stubMaintenanceService struct{}

func (stubMaintenanceService) AuditPalace(context.Context,
	seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
	return seam.PalaceMaintenanceAudit{}, nil
}

func (stubMaintenanceService) RepairPalace(context.Context,
	seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	return seam.PalaceMaintenanceRepairReceipt{}, nil
}

// A zero wiring — the honest state of a host with no configured Palace directory —
// must yield NIL interfaces, not interfaces holding nil pointers.
func TestZeroPalaceWiringsYieldNilServiceInterfaces(t *testing.T) {
	if service := (palaceRecallWiring{}).recallService(); service != nil {
		t.Errorf("recallService() = %#v, want a nil interface", service)
	}
	if whiff := (palaceRecallWiring{}).whiffService(); whiff != nil {
		t.Errorf("whiffService() = %#v, want a nil interface", whiff)
	}
	if (palaceMaintenanceWiring{}).maintenance != nil {
		t.Error("a zero maintenance wiring holds a non-nil service")
	}
}

// Both registrars report registered=false, and register nothing, when either the
// registry or the service is absent. A nil registry is the headless path's real
// state and is not a failure.
func TestRegistrarsRegisterNothingWithoutBothHalves(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	wiredRecall := palaceRecallWiring{Service: palacestore.NewRecallService(nil, nil, nil, nil, log)}
	wiredMaintenance := palaceMaintenanceWiring{maintenance: stubMaintenanceService{}}

	for name, registered := range map[string]bool{
		"recall, no registry":      wiredRecall.registerRecallTool(nil, log),
		"recall, no service":       palaceRecallWiring{}.registerRecallTool(tools.NewRegistry(), log),
		"maintenance, no registry": wiredMaintenance.registerMaintenanceTool(nil, log),
		"maintenance, no service":  palaceMaintenanceWiring{}.registerMaintenanceTool(tools.NewRegistry(), log),
	} {
		if registered {
			t.Errorf("%s: registered = true, want false", name)
		}
	}

	// A registry handed a wiring with no service must stay empty rather than gain a
	// definition whose handler would refuse every call.
	registry := tools.NewRegistry()
	palaceRecallWiring{}.registerRecallTool(registry, log)
	palaceMaintenanceWiring{}.registerMaintenanceTool(registry, log)
	if definitions := registry.Definitions(); len(definitions) != 0 {
		t.Fatalf("an unwired registration reached the registry: %+v", definitions)
	}
}

// With both halves present each registrar mounts its family on the agent registry,
// which is what a windowed host's tool list then serves.
func TestRegistrarsMountTheirFamilyOnTheAgentRegistry(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	registry := tools.NewRegistry()
	recall := palaceRecallWiring{Service: palacestore.NewRecallService(nil, nil, nil, nil, log)}
	maintenance := palaceMaintenanceWiring{maintenance: stubMaintenanceService{}}
	if !recall.registerRecallTool(registry, log) {
		t.Fatal("palace_recall was not registered with both halves present")
	}
	if !maintenance.registerMaintenanceTool(registry, log) {
		t.Fatal("palace_maintenance was not registered with both halves present")
	}
	listed := make(map[string]bool)
	for _, definition := range registry.Definitions() {
		listed[definition.Name] = true
	}
	for _, name := range []string{toolspalacerecall.FamilyName, toolspalacemaintenance.FamilyName} {
		if !listed[name] {
			t.Errorf("the agent registry does not list %s; listed = %v", name, listed)
		}
	}
}
