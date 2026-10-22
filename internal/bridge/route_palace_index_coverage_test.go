package bridge

// W-native; no quarry provenance. Targeted regression support for the exact
// silent failure docs/claude-code-palace-2c-result-2026-09-22.md records under
// "Cross-owner wiring left undone": the Palace maintenance and index-coverage
// SERVICES were built and the bridge Deps literal that feeds them was never
// filled, so gormlin.palace.maintenance.audit.v1 answered ERR-ROUTE-UNAVAILABLE
// forever while build, vet and every internal/palace test stayed green.
//
// It asserts both halves at the wire: a wired Deps REACHES the service with the
// request the page sent, and an unwired one produces a named refusal rather than a
// zeroed coverage report — "0 embedded" and "could not read the database" are
// opposite facts (palace-index-coverage.v1.md, Failure). The full witness is still
// a coverage read from Admin › Memory with its projection trace.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingCoverage struct {
	seen  seam.PalaceIndexCoverageQuery
	calls int
}

func (r *recordingCoverage) ReadIndexCoverage(_ context.Context,
	in seam.PalaceIndexCoverageQuery) (seam.PalaceIndexCoverageReply, error) {
	r.calls, r.seen = r.calls+1, in
	return seam.PalaceIndexCoverageReply{Database: in.Database, State: "ready", Memories: 41,
		Embedded: 29, Missing: 8, OtherCohorts: []seam.PalaceIndexCoverageOtherCohort{}}, nil
}

type recordingAudit struct {
	seen  seam.PalaceMaintenanceAuditQuery
	calls int
}

func (r *recordingAudit) AuditPalace(_ context.Context,
	in seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
	r.calls, r.seen = r.calls+1, in
	return seam.PalaceMaintenanceAudit{Database: in.Database, State: "ready"}, nil
}

func (r *recordingAudit) RepairPalace(_ context.Context,
	_ seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	return seam.PalaceMaintenanceRepairReceipt{}, nil
}

func sendQuery(t *testing.T, deps Deps, schema string, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": schema, "correlation_id": "corr-" + schema, "payload": payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindQuery), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no reply posted for %s", schema)
	return postedMessage{}
}

func palaceMaintenanceDeps(coverage seam.PalaceIndexCoverageService,
	maintenance seam.PalaceMaintenanceService) Deps {
	return Deps{
		Endpoint:            &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:               NewLanes(DefaultLaneConfig(), nil),
		PalaceIndexCoverage: coverage,
		PalaceMaintenance:   maintenance,
	}
}

func TestPalaceIndexCoverageQueryReachesTheService(t *testing.T) {
	service := &recordingCoverage{}
	post := sendQuery(t, palaceMaintenanceDeps(service, nil), SchemaPalaceIndexCoverage,
		map[string]any{"database": "fixture", "freshness": "current", "sample_limit": 10})

	if service.calls != 1 {
		t.Fatalf("service calls = %d, want exactly one; the route did not reach the service", service.calls)
	}
	if service.seen.Database != "fixture" || service.seen.Freshness != "current" || service.seen.SampleLimit != 10 {
		t.Fatalf("decoded query = %#v, want the sent database, freshness and sample_limit", service.seen)
	}
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("payload type = %T (a refusal, not the projection's reply)", post.payload)
	}
	reply, ok := outer.Inner.(seam.PalaceIndexCoverageReply)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceIndexCoverageReply", outer.Inner)
	}
	if reply.Embedded != 29 || reply.Missing != 8 {
		t.Fatalf("reply counts = %d embedded / %d missing, want the projection's own", reply.Embedded, reply.Missing)
	}
}

// The nil-dependency case this file exists for, on both routes at once.
func TestUnwiredPalaceMaintenanceAndCoverageRefuse(t *testing.T) {
	for schema, payload := range map[string]map[string]any{
		SchemaPalaceIndexCoverage:    {"database": "fixture"},
		SchemaPalaceMaintenanceAudit: {"database": "fixture"},
	} {
		post := sendQuery(t, palaceMaintenanceDeps(nil, nil), schema, payload)
		outer, ok := post.payload.(errorPayload)
		if !ok {
			t.Fatalf("%s: payload type = %T, want a bridge error reply", schema, post.payload)
		}
		if outer.Payload.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: refusal code = %q, want %q", schema, outer.Payload.Code, seam.CodeRouteUnavailable)
		}
		if outer.Payload.SchemaVersionSeen != schema {
			t.Errorf("%s: refusal names schema %q", schema, outer.Payload.SchemaVersionSeen)
		}
	}
}

// Wiring one does not wire the other: they are separate authorities, and a host
// with a coverage projection and no maintenance service must say so per route.
func TestCoverageAndMaintenanceRefuseIndependently(t *testing.T) {
	audit := &recordingAudit{}
	post := sendQuery(t, palaceMaintenanceDeps(nil, audit), SchemaPalaceMaintenanceAudit,
		map[string]any{"database": "fixture"})
	if audit.calls != 1 {
		t.Fatalf("audit calls = %d, want one with coverage unwired", audit.calls)
	}
	if _, refused := post.payload.(errorPayload); refused {
		t.Fatal("the audit route refused because coverage was unwired")
	}

	coverage := &recordingCoverage{}
	post = sendQuery(t, palaceMaintenanceDeps(coverage, nil), SchemaPalaceIndexCoverage,
		map[string]any{"database": "fixture"})
	if coverage.calls != 1 {
		t.Fatalf("coverage calls = %d, want one with maintenance unwired", coverage.calls)
	}
	if _, refused := post.payload.(errorPayload); refused {
		t.Fatal("the coverage route refused because maintenance was unwired")
	}
}

// Strict decoding at the transport edge: an unknown field is refused, not ignored.
func TestCoverageRefusesAnUnknownField(t *testing.T) {
	service := &recordingCoverage{}
	post := sendQuery(t, palaceMaintenanceDeps(service, nil), SchemaPalaceIndexCoverage,
		map[string]any{"database": "fixture", "cohort": "nomic-embed-text"})
	if service.calls != 0 {
		t.Fatal("an unknown field reached the projection")
	}
	outer, ok := post.payload.(errorPayload)
	if !ok {
		t.Fatalf("payload type = %T, want a bridge error reply", post.payload)
	}
	if outer.Payload.Code != seam.CodeProtocolUnqualified {
		t.Errorf("refusal code = %q, want %q", outer.Payload.Code, seam.CodeProtocolUnqualified)
	}
}
