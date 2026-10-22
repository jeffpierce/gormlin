package palacemaintenance

// family_test.go — value-level cover for palace_maintenance, driven through the
// real Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// This file carries the `audit` action and the helpers both halves share;
// repair_test.go carries `repair`, the four gate arguments and the field
// partition — a named split at a function boundary for CLAUDE.md's 300-line
// bound.
//
// Together they protect five things and deliberately nothing else:
//
//   - each action reaches its own service method with the payload as sent, and the
//     reply comes back verbatim;
//   - the audit's empty finding set is a SUCCESS and is distinguishable from an
//     unavailable database, which the contract states in those words;
//   - the two gate booleans are required and each refusal names the gate that was
//     not sent — the one rule this leaf enforces on its own account;
//   - a service refusal that names a held gate arrives as a RECEIPT, not as a Go
//     error, because "any disagreement is a preview naming the gate that held" is
//     an answer;
//   - a nil service refuses both actions with a typed unavailable code and no
//     body.
//
// They assert nothing about which gate should hold, how a preview_digest is
// computed, or what a mechanical Subject looks like: those belong to the
// maintenance service under palace-authority-maintenance.v1.md.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recordingMaintenance struct {
	audits     []seam.PalaceMaintenanceAuditQuery
	repairs    []seam.PalaceMaintenanceRepairRequest
	audit      seam.PalaceMaintenanceAudit
	receipt    seam.PalaceMaintenanceRepairReceipt
	failWith   error
	auditCall  int
	repairCall int
}

func (r *recordingMaintenance) AuditPalace(_ context.Context,
	in seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
	r.auditCall++
	r.audits = append(r.audits, in)
	return r.audit, r.failWith
}

func (r *recordingMaintenance) RepairPalace(_ context.Context,
	in seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	r.repairCall++
	r.repairs = append(r.repairs, in)
	return r.receipt, r.failWith
}

func callMaintenance(t *testing.T, service seam.PalaceMaintenanceService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed
}

// ACTION audit: the page options reach the service and the whole reply comes back
// unchanged, including the counts the contract says are read from the coverage
// projection rather than recounted.
func TestAuditReachesTheServiceAndReturnsItsReplyVerbatim(t *testing.T) {
	service := &recordingMaintenance{audit: seam.PalaceMaintenanceAudit{
		Database:   "prime",
		Generation: seam.PalaceMaintenanceGeneration{Sequence: 9, Digest: "feed1234", GraphRevision: 4},
		State:      "ready", Offset: 20, Limit: 50,
		Memories: 120, Archived: 3, Foundational: 2, Edges: 40,
		EmptySubjectTotal: 2,
		EmptySubjects: []seam.PalaceMaintenanceEmptySubject{
			{MemoryID: 11, ContentPreview: "a bounded preview", CreatedAt: "2026-09-01T00:00:00Z"}},
		MissingVector: 7, Embedded: 113,
		Cohorts:                   []seam.PalaceMaintenanceCohort{{Model: "nomic", Memories: 113}},
		DanglingEdgeTotal:         1,
		DanglingEdges:             []seam.PalaceMaintenanceDanglingEdge{{SourceID: 5, TargetID: 99, MissingTarget: true}},
		UnclassifiedRelationTotal: 1,
		UnclassifiedRelations:     []seam.PalaceMaintenanceUnclassifiedRelation{{RelationType: "vibes", Rows: 2}},
		Authority:                 seam.PalaceMaintenanceAuthorityFindings{Claims: 4, Excluded: 1, Collapse: "ok"},
		SimilarityDuplicatesOwner: "contracts/catalog/palace-similarity.v1.md",
	}}
	result, err := callMaintenance(t, service,
		`{"action":"audit","database":"prime","offset":20,"limit":50,"freshness":"current","include_rows":true}`)
	if err != nil {
		t.Fatalf("audit refused: %v", err)
	}
	if service.auditCall != 1 || service.repairCall != 0 {
		t.Fatalf("calls: audit=%d repair=%d, want exactly one audit", service.auditCall, service.repairCall)
	}
	got := service.audits[0]
	if got.Database != "prime" || got.Offset != 20 || got.Limit != 50 ||
		got.Freshness != "current" || !got.IncludeRows {
		t.Fatalf("the audit query reached the service altered: %+v", got)
	}
	var out auditResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	if !out.UntrustedData {
		t.Error("the result is not marked untrusted_data")
	}
	if out.Audit.Generation.Sequence != 9 || out.Audit.Generation.Digest != "feed1234" ||
		out.Audit.MissingVector != 7 || out.Audit.Embedded != 113 ||
		out.Audit.Authority.Excluded != 1 || out.Audit.Authority.Collapse != "ok" ||
		out.Audit.SimilarityDuplicatesOwner == "" {
		t.Fatalf("the audit was not carried verbatim: %+v", out.Audit)
	}
	if len(out.Audit.EmptySubjects) != 1 || out.Audit.EmptySubjects[0].ContentPreview != "a bounded preview" {
		t.Fatalf("the bounded preview was not carried: %+v", out.Audit.EmptySubjects)
	}
}

// An EMPTY finding set is success and differs from an unavailable database: the
// state field says which, and the tool returns a body either way.
func TestAnEmptyAuditIsASuccessfulReadWithItsState(t *testing.T) {
	service := &recordingMaintenance{audit: seam.PalaceMaintenanceAudit{
		Database: "witness", State: "empty",
		Generation: seam.PalaceMaintenanceGeneration{Sequence: 1}}}
	result, err := callMaintenance(t, service, `{"action":"audit","database":"witness"}`)
	if err != nil {
		t.Fatalf("an empty audit was refused: %v", err)
	}
	if result.IsError {
		t.Error("an empty finding set was reported as a tool error")
	}
	var out auditResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v", err)
	}
	if out.Audit.State != "empty" || out.Audit.EmptySubjectTotal != 0 {
		t.Fatalf("the empty audit lost its state: %+v", out.Audit)
	}
}
