package palacemaintenance

// repair_test.go — the `repair` half of palace_maintenance's value-level cover.
// Same header as family_test.go; a named split at a function boundary for
// CLAUDE.md's 300-line bound. The shared helpers (recordingMaintenance,
// callMaintenance, refusal) live in family_test.go.
//
// W-native; no quarry provenance.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ACTION repair: every field reaches the service, `repair_action` maps onto the
// seam request's Action, and the ids list is copied.
func TestRepairReachesTheServiceWithAllFourGateArguments(t *testing.T) {
	service := &recordingMaintenance{receipt: seam.PalaceMaintenanceRepairReceipt{
		CommandID: "cmd-1", Database: "prime", Action: seam.PalaceMaintenanceActionRepairSubjects,
		Outcome: seam.PalaceMaintenanceOutcomeApplied, PreviewDigest: "dig", RequestDigest: "req",
		BackupReceiptID: "bkp-1", BackupVerify: "ok", Planned: 2, Repaired: 2, AddOnly: true,
		Targets: []seam.PalaceMaintenanceRepairTarget{{MemoryID: 11,
			Disposition: seam.PalaceMaintenanceDispositionRepaired, ProposedSubject: "first eighty runes"}},
	}}
	result, err := callMaintenance(t, service, `{"action":"repair","database":"prime","command_id":"cmd-1",`+
		`"repair_action":"repair_subjects","dry_run":false,"confirm":true,"ids":[11,12],`+
		`"backup_receipt_id":"bkp-1","preview_digest":"dig"}`)
	if err != nil {
		t.Fatalf("repair refused: %v", err)
	}
	if service.repairCall != 1 || service.auditCall != 0 {
		t.Fatalf("calls: audit=%d repair=%d, want exactly one repair", service.auditCall, service.repairCall)
	}
	got := service.repairs[0]
	if got.CommandID != "cmd-1" || got.Database != "prime" ||
		got.Action != seam.PalaceMaintenanceActionRepairSubjects ||
		got.DryRun || !got.Confirm || got.BackupReceiptID != "bkp-1" || got.PreviewDigest != "dig" {
		t.Fatalf("the repair request reached the service altered: %+v", got)
	}
	if len(got.IDs) != 2 || got.IDs[0] != 11 || got.IDs[1] != 12 {
		t.Fatalf("the explicit ids list reached the service altered: %+v", got.IDs)
	}
	var out repairResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	if out.Receipt.Outcome != seam.PalaceMaintenanceOutcomeApplied || out.Receipt.Repaired != 2 ||
		out.Receipt.BackupReceiptID != "bkp-1" || out.Receipt.BackupVerify != "ok" || !out.Receipt.AddOnly {
		t.Fatalf("the receipt was not carried verbatim: %+v", out.Receipt)
	}
	if len(out.Receipt.Targets) != 1 || out.Receipt.Targets[0].Disposition != seam.PalaceMaintenanceDispositionRepaired {
		t.Fatalf("the per-target disposition was not carried: %+v", out.Receipt.Targets)
	}
}

// An absent ids list stays absent: absence selects the whole finding set, which is
// the service's decision, not a value this leaf fills in.
func TestAnAbsentIDListStaysAbsent(t *testing.T) {
	service := &recordingMaintenance{}
	if _, err := callMaintenance(t, service, `{"action":"repair","database":"prime","command_id":"c",`+
		`"repair_action":"prune_edges","dry_run":true,"confirm":false}`); err != nil {
		t.Fatalf("repair refused: %v", err)
	}
	if service.repairs[0].IDs != nil {
		t.Fatalf("ids = %+v, want nil so the service sees absence as absence", service.repairs[0].IDs)
	}
}

// The one rule this leaf enforces itself: neither gate boolean has a default, and
// the refusal NAMES the gate that was not sent so a truncated call is diagnosable.
func TestRepairRefusesAMissingGateBooleanByName(t *testing.T) {
	service := &recordingMaintenance{}
	for arguments, wantNamed := range map[string]string{
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"repair_subjects","confirm":true}`:  "dry_run",
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"repair_subjects","dry_run":false}`: "confirm",
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"repair_subjects"}`:                 "dry_run",
	} {
		err := refusal(t, mustRefuse(t, service, arguments))
		if err.Code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", arguments, err.Code, seam.CodeProtocolUnqualified)
		}
		if !strings.Contains(err.Message, wantNamed) {
			t.Errorf("%s: message %q does not name the missing gate %q", arguments, err.Message, wantNamed)
		}
	}
	if service.repairCall != 0 {
		t.Fatalf("a gate-less repair still reached the service %d time(s)", service.repairCall)
	}
}

func mustRefuse(t *testing.T, service seam.PalaceMaintenanceService, arguments string) error {
	t.Helper()
	_, err := callMaintenance(t, service, arguments)
	return err
}

// The field partition, in both directions.
func TestTheTwoActionsDoNotShareEachOthersFields(t *testing.T) {
	service := &recordingMaintenance{}
	for _, arguments := range []string{
		`{"action":"audit","database":"prime","confirm":true}`,
		`{"action":"audit","database":"prime","repair_action":"prune_edges"}`,
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"prune_edges","dry_run":true,"confirm":false,"offset":10}`,
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"prune_edges","dry_run":true,"confirm":false,"freshness":"current"}`,
		`{"action":"audit","database":"prime","surprise":true}`,
		`{"action":"audit","database":"prime"}{"action":"audit","database":"prime"}`,
		`{"action":"sideways","database":"prime"}`,
		``,
	} {
		err := refusal(t, mustRefuse(t, service, arguments))
		if err.Code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", arguments, err.Code, seam.CodeProtocolUnqualified)
		}
	}
	if service.auditCall != 0 || service.repairCall != 0 {
		t.Fatalf("a refused request still reached the service: audit=%d repair=%d",
			service.auditCall, service.repairCall)
	}
}

// A held gate is an ANSWER: the service returns a refused receipt naming the gate,
// and the tool returns it as a successful read rather than converting it into a
// transport error the caller cannot read the gate out of.
func TestAHeldGateComesBackAsAReceiptNotAnError(t *testing.T) {
	service := &recordingMaintenance{receipt: seam.PalaceMaintenanceRepairReceipt{
		CommandID: "cmd-2", Database: "prime", Action: seam.PalaceMaintenanceActionRepairSubjects,
		Outcome: seam.PalaceMaintenanceOutcomeRefused, Gate: "backup_receipt_id",
		Cause: "backup_receipt_required", BackupVerify: "absent", Planned: 2, WouldRepair: 2}}
	result, err := callMaintenance(t, service, `{"action":"repair","database":"prime","command_id":"cmd-2",`+
		`"repair_action":"repair_subjects","dry_run":false,"confirm":true,"preview_digest":"dig"}`)
	if err != nil {
		t.Fatalf("a gate refusal was turned into a tool error: %v", err)
	}
	var out repairResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v", err)
	}
	if out.Receipt.Outcome != seam.PalaceMaintenanceOutcomeRefused ||
		out.Receipt.Gate != "backup_receipt_id" || out.Receipt.Cause != "backup_receipt_required" ||
		out.Receipt.BackupVerify != "absent" {
		t.Fatalf("the gate that held was not carried to the caller: %+v", out.Receipt)
	}
	if out.Receipt.Repaired != 0 {
		t.Errorf("a refused repair reported %d repaired", out.Receipt.Repaired)
	}
}

// A nil service refuses both actions with a typed unavailable code and no body: an
// absent or unreadable snapshot "is never an empty audit".
func TestNilServiceRefusesBothActionsAndReturnsNoBody(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"audit","database":"prime"}`,
		`{"action":"repair","database":"prime","command_id":"c","repair_action":"prune_edges","dry_run":true,"confirm":false}`,
	} {
		result, err := callMaintenance(t, nil, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %s, want %s", arguments, typed.Code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" || len(result.Blocks) != 0 {
			t.Errorf("%s: an unavailable service returned a body: %+v", arguments, result)
		}
	}
}

// The service's own typed code survives: a commit conflict and a stale Generation
// call for different caller behaviour and must not collapse into one route error.
func TestTheServicesTypedCodeIsPreserved(t *testing.T) {
	for _, code := range []seam.Code{seam.CodeGenerationStale, seam.CodeCommitConflict} {
		service := &recordingMaintenance{failWith: seam.TypedError{Code: code, Message: "refused"}}
		_, err := callMaintenance(t, service, `{"action":"audit","database":"prime"}`)
		if typed := refusal(t, err); typed.Code != code {
			t.Errorf("code = %s, want the producer's %s", typed.Code, code)
		}
	}
}
