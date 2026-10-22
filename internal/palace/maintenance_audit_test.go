package palace

// maintenance_audit_test.go — W-native, over the seam's fresh-temporary-store
// fixture (ruling 51): memories and edges are authored through the REAL Store
// command surface (Open, MutateMemory, MutateGraph), never by reaching into a
// snapshot, so what the audit reads is what the operator surface would have written.
// The quarry had no audit test at all (engine_maintenance_test.go exercises
// AllMemories/AllEdges on a locked *Engine, which does not port), so nothing is
// "not carried" here.
//
// It also carries the write-fork vocabulary assertions
// authority_write_collision.go's header names, because the maintenance audit is v1's
// only producer of that vocabulary (ruling 33, contradiction 2).

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type maintenanceFixture struct {
	t        *testing.T
	ctx      context.Context
	store    *Store
	service  *MaintenanceService
	revision uint64
	seq      int
}

func newMaintenanceFixture(t *testing.T) *maintenanceFixture {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return &maintenanceFixture{t: t, ctx: ctx, store: store,
		service: NewMaintenanceService(store, nil, nil, slog.New(slog.DiscardHandler))}
}

func (f *maintenanceFixture) nextCommandID() string {
	f.seq++
	return fmt.Sprintf("maintenance-fixture-%d", f.seq)
}

func (f *maintenanceFixture) memory(subject, content string) int64 {
	f.t.Helper()
	receipt, err := f.store.MutateMemory(f.ctx, seam.PalaceMemoryMutation{
		CommandID: f.nextCommandID(), Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content},
	})
	if err != nil {
		f.t.Fatalf("MutateMemory(%q): %v", subject, err)
	}
	return receipt.Memory.ID
}

func (f *maintenanceFixture) link(source, target int64, relation string) {
	f.t.Helper()
	strength := 1.0
	expected := f.revision
	receipt, err := f.store.MutateGraph(f.ctx, seam.PalaceGraphMutation{
		CommandID: f.nextCommandID(), Database: "main", Action: "link",
		SourceID: source, TargetID: target, RelationType: relation,
		ExpectedRevision: &expected, Strength: &strength,
	})
	if err != nil {
		f.t.Fatalf("MutateGraph(%d->%d %s): %v", source, target, relation, err)
	}
	f.revision = receipt.GraphRevision
}

func (f *maintenanceFixture) audit() seam.PalaceMaintenanceAudit {
	f.t.Helper()
	audit, err := f.service.AuditPalace(f.ctx, seam.PalaceMaintenanceAuditQuery{Database: "main"})
	if err != nil {
		f.t.Fatalf("AuditPalace: %v", err)
	}
	return audit
}

// The audit names the Generation it read, counts every row including archived ones,
// and reports an empty-subject row with a bounded preview and never its content.
func TestAuditPalaceCountsTotalsAndEmptySubjects(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("has a subject", "body one")
	empty := f.memory("", "the second memory's whole body, which the audit must not carry")

	audit := f.audit()
	if audit.Database != "main" || audit.Generation.Sequence == 0 || audit.Generation.Digest == "" {
		t.Fatalf("audit did not name its Generation: %+v", audit.Generation)
	}
	if audit.State != string(ProjectionReady) {
		t.Fatalf("state = %q, want ready", audit.State)
	}
	if audit.Memories != 2 {
		t.Fatalf("memories = %d, want 2", audit.Memories)
	}
	if audit.EmptySubjectTotal != 1 || len(audit.EmptySubjects) != 1 {
		t.Fatalf("empty subjects = %d / %+v, want exactly one", audit.EmptySubjectTotal, audit.EmptySubjects)
	}
	if audit.EmptySubjects[0].MemoryID != empty {
		t.Fatalf("empty subject id = %d, want %d", audit.EmptySubjects[0].MemoryID, empty)
	}
	if audit.EmptySubjects[0].ContentPreview == "" || audit.EmptySubjects[0].CreatedAt == "" {
		t.Fatalf("empty-subject finding lost its preview or created-at: %+v", audit.EmptySubjects[0])
	}
	// The vector half is delegated, never counted here, so an unwired coverage
	// projection says so rather than reporting zero missing vectors as a fact.
	if audit.CoverageUnavailable != "index_coverage_unwired" {
		t.Fatalf("coverage = %q, want the delegation named as unwired", audit.CoverageUnavailable)
	}
	if audit.SimilarityDuplicatesOwner == "" {
		t.Fatal("the audit did not name the similarity-duplicates boundary it declines to cross")
	}
}

// An empty finding set is SUCCESS and differs from an unavailable database.
func TestAuditPalaceEmptyFindingSetIsSuccess(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("clean", "body")
	audit := f.audit()
	if audit.State != string(ProjectionReady) {
		t.Fatalf("state = %q, want ready", audit.State)
	}
	if audit.EmptySubjectTotal != 0 || audit.DanglingEdgeTotal != 0 || audit.Authority.Claims != 0 {
		t.Fatalf("a clean database reported findings: %+v", audit)
	}
	if audit.EmptySubjects == nil || audit.DanglingEdges == nil {
		t.Fatal("an empty page came back nil rather than empty, which reads as absent")
	}
}

// An absent database is projection_unavailable, NEVER an empty audit: nothing may
// conclude "no findings" from a snapshot that failed to load.
func TestAuditPalaceAbsentDatabaseIsUnavailableNotEmpty(t *testing.T) {
	f := newMaintenanceFixture(t)
	_, err := f.service.AuditPalace(f.ctx, seam.PalaceMaintenanceAuditQuery{Database: "no-such-db"})
	if err == nil {
		t.Fatal("an absent database produced an audit instead of a refusal")
	}
	typed, ok := err.(seam.TypedError)
	if !ok || typed.Code != seam.CodeRouteUnavailable {
		t.Fatalf("error = %v, want ERR-ROUTE-UNAVAILABLE", err)
	}
}

// The audit requires an explicitly named database and an in-range page: no implicit
// default target, and an out-of-range page refuses rather than silently clamping,
// which would report a truncated finding set as complete.
func TestAuditPalaceRefusesUnqualifiedDatabaseAndBadPage(t *testing.T) {
	f := newMaintenanceFixture(t)
	if _, err := f.service.AuditPalace(f.ctx, seam.PalaceMaintenanceAuditQuery{}); err == nil {
		t.Fatal("an unqualified database was accepted")
	}
	_, err := f.service.AuditPalace(f.ctx, seam.PalaceMaintenanceAuditQuery{Database: "main",
		Limit: seam.PalaceMaintenanceAuditFindingPageBound + 1})
	if err == nil {
		t.Fatal("a page limit past the bound was accepted")
	}
	if _, err := f.service.AuditPalace(f.ctx, seam.PalaceMaintenanceAuditQuery{Database: "main", Offset: -1}); err == nil {
		t.Fatal("a negative offset was accepted")
	}
}

// The authority half: a supersedes claim excludes its target from the pool, a second
// claim on the same target is a fork head presentation, and two claims FROM one
// source are a write-fork condition audit reports (ruling 33's v1 answer).
func TestAuditPalaceReportsAuthorityFindings(t *testing.T) {
	f := newMaintenanceFixture(t)
	base := f.memory("base", "the superseded one")
	newer := f.memory("newer", "one replacement")
	alternate := f.memory("alternate", "another replacement")
	f.link(newer, base, RelationSupersedes)
	f.link(alternate, base, RelationSupersedes)

	audit := f.audit()
	if audit.Authority.Claims != 2 {
		t.Fatalf("claims = %d, want the two authored supersedes rows", audit.Authority.Claims)
	}
	if audit.Authority.Excluded != 1 {
		t.Fatalf("excluded = %d, want the one superseded target", audit.Authority.Excluded)
	}
	if audit.Authority.ForkHeadTotal != 1 || len(audit.Authority.ForkHeads) != 1 {
		t.Fatalf("fork heads = %d / %+v, want one forked lineage", audit.Authority.ForkHeadTotal, audit.Authority.ForkHeads)
	}
	fork := audit.Authority.ForkHeads[0]
	if fork.Action != seam.PalaceAuthorityActionForkPresentation {
		t.Fatalf("fork receipt action = %q, want fork_presentation", fork.Action)
	}
	if fork.Subject == nil || fork.Subject.StableID != fmt.Sprintf("%d", base) {
		t.Fatalf("fork subject = %+v, want the shared lineage %d", fork.Subject, base)
	}
	if len(fork.Nodes) != 2 {
		t.Fatalf("fork heads = %+v, want both competing heads presented", fork.Nodes)
	}
	if audit.Authority.Collapse != "ok" {
		t.Fatalf("collapse = %q, want ok with no duplicate_of claims", audit.Authority.Collapse)
	}
	if audit.Authority.WriteForkTotal != 0 {
		t.Fatalf("write forks = %d, want none: both claims name the same target", audit.Authority.WriteForkTotal)
	}
}

// Two active exclusionary claims FROM one source is the write-fork condition. v1
// reports it here and nowhere else.
func TestAuditPalaceReportsWriteForkCondition(t *testing.T) {
	f := newMaintenanceFixture(t)
	source := f.memory("source", "the forking source")
	first := f.memory("first", "one branch")
	second := f.memory("second", "another branch")
	f.link(source, first, RelationSupersedes)
	f.link(source, second, RelationSupersedes)

	audit := f.audit()
	if audit.Authority.WriteForkTotal != 1 || len(audit.Authority.WriteForks) != 1 {
		t.Fatalf("write forks = %d / %+v, want one", audit.Authority.WriteForkTotal, audit.Authority.WriteForks)
	}
	finding := audit.Authority.WriteForks[0]
	if finding.Action != seam.PalaceAuthorityActionWriteFork {
		t.Fatalf("action = %q, want write_fork", finding.Action)
	}
	if finding.Subject == nil || finding.Subject.StableID != fmt.Sprintf("%d", source) {
		t.Fatalf("subject = %+v, want the forking source %d", finding.Subject, source)
	}
	if len(finding.Nodes) != 2 || len(finding.Edges) != 2 {
		t.Fatalf("finding = %+v, want both branches with their claims", finding)
	}
	for _, claim := range finding.Edges {
		if claim.Provenance.Actor == "" || claim.ValidFrom == "" {
			t.Fatalf("a reported claim lost its provenance or validity: %+v", claim)
		}
	}
}

// A contradiction is surfaced as a neutral bundle with NO subject: naming a side
// would invent a precedence the claim does not assert.
func TestAuditPalaceReportsContradictionBundlesWithoutASubject(t *testing.T) {
	f := newMaintenanceFixture(t)
	left := f.memory("left", "one side")
	right := f.memory("right", "the other side")
	f.link(left, right, RelationContradicts)

	audit := f.audit()
	if audit.Authority.ConflictTotal != 1 || len(audit.Authority.Conflicts) != 1 {
		t.Fatalf("conflicts = %d / %+v, want one bundle", audit.Authority.ConflictTotal, audit.Authority.Conflicts)
	}
	if audit.Authority.Conflicts[0].Receipt.Subject != nil {
		t.Fatal("a symmetric contradiction bundle named a subject")
	}
}

// A duplicate_of fork is reported as collapse=fork with its cause, not as an error
// and not as an empty audit: it is a graph-authoring problem, observable in place.
func TestAuditPalaceReportsDuplicateForkAsCollapseFinding(t *testing.T) {
	f := newMaintenanceFixture(t)
	source := f.memory("source", "the duplicate")
	first := f.memory("first", "one canonical")
	second := f.memory("second", "another canonical")
	f.link(source, first, RelationDuplicateOf)
	f.link(source, second, RelationDuplicateOf)

	audit := f.audit()
	if audit.Authority.Collapse != "fork" || audit.Authority.CollapseCause != "duplicate_of_fork" {
		t.Fatalf("collapse = %q / %q, want fork / duplicate_of_fork",
			audit.Authority.Collapse, audit.Authority.CollapseCause)
	}
}

// An audit must not corrupt the recall-frequency signal it checks on everyone else's
// behalf: no AccessCount and no LastAccessed moves.
func TestAuditPalaceBumpsNoAccessTracking(t *testing.T) {
	f := newMaintenanceFixture(t)
	id := f.memory("tracked", "body")
	before, err := f.store.Get(f.ctx, "main", id)
	if err != nil {
		t.Fatalf("Get before: %v", err)
	}
	f.audit()
	f.audit()
	after, err := f.store.Get(f.ctx, "main", id)
	if err != nil {
		t.Fatalf("Get after: %v", err)
	}
	if after.AccessCount != before.AccessCount || !after.LastAccessed.Equal(before.LastAccessed) {
		t.Fatalf("audit moved access tracking: %d/%v -> %d/%v",
			before.AccessCount, before.LastAccessed, after.AccessCount, after.LastAccessed)
	}
}
