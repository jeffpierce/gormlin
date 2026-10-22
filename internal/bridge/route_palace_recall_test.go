package bridge

// W-native. Targeted regression support for one concrete shared wire contract:
// gormlin.palace.recall.query.v1 must REACH seam.PalaceRecallService with the
// request the Admin › Memory recall control sent, and must refuse rather than
// answer an empty page when no service is wired.
//
// It exists because the route and the service were wired together by a different
// file than either of them (cmd/gormlin/palace_recall.go feeding
// bridge.Deps.PalaceRecall), and a nil dependency there is invisible from a
// passing build and from every internal/palace test: the page would simply be
// told "Memory Bank recall is unavailable" forever. That is the expensive silent
// failure this file protects, and the full witness is still a recall run from
// Admin › Memory › Memory Bank with its stage trace.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordingRecall answers both actions and keeps exactly what the route decoded,
// so the assertion is about the wire and not about the pipeline.
type recordingRecall struct {
	single seam.PalaceRecallSingleRequest
	many   seam.PalaceRecallManyRequest
	calls  int
}

func (r *recordingRecall) RecallSingle(_ context.Context, in seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	r.calls++
	r.single = in
	return seam.PalaceRecallPage{Scope: seam.PalaceRecallScopeSingle, SearchMethod: "bm25f",
		GateReasonCode: "passed_bm25f_floor", Count: 0, Results: []seam.PalaceRecallItem{},
		Generations: []seam.PalaceRecallGeneration{}, ObservedAt: "2026-09-21T00:00:00Z"}, nil
}

func (r *recordingRecall) RecallMany(_ context.Context, in seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	r.calls++
	r.many = in
	return seam.PalaceRecallPage{Scope: seam.PalaceRecallScopeMulti, SearchMethod: "bm25f",
		GateReasonCode: "rejected_empty", Count: 0, Results: []seam.PalaceRecallItem{},
		Generations: []seam.PalaceRecallGeneration{}, ObservedAt: "2026-09-21T00:00:00Z"}, nil
}

func recallDeps(t *testing.T, service seam.PalaceRecallService) Deps {
	t.Helper()
	return Deps{
		Endpoint:     &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:        NewLanes(DefaultLaneConfig(), nil),
		PalaceRecall: service,
	}
}

func sendRecall(t *testing.T, deps Deps, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": SchemaPalaceRecallQuery,
		"correlation_id": "corr-recall",
		"payload":        payload,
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
	t.Fatal("no reply posted for the Palace recall query")
	return postedMessage{}
}

func recallReplyPage(t *testing.T, post postedMessage) seam.PalaceRecallPage {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T (a refusal, not the service's page)", post.payload)
	}
	if outer.SchemaVersion != SchemaPalaceRecallQuery {
		t.Fatalf("reply schema = %q, want %q", outer.SchemaVersion, SchemaPalaceRecallQuery)
	}
	page, ok := outer.Inner.(seam.PalaceRecallPage)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceRecallPage", outer.Inner)
	}
	return page
}

func recallRefusal(t *testing.T, post postedMessage) bridgeErrorPayload {
	t.Helper()
	outer, ok := post.payload.(errorPayload)
	if !ok {
		t.Fatalf("payload type = %T, want a bridge error reply", post.payload)
	}
	if outer.SchemaVersion != SchemaBridgeError {
		t.Fatalf("refusal schema = %q, want %q", outer.SchemaVersion, SchemaBridgeError)
	}
	return outer.Payload
}

func TestPalaceRecallQueryReachesTheService(t *testing.T) {
	service := &recordingRecall{}
	post := sendRecall(t, recallDeps(t, service), map[string]any{
		"action": PalaceRecallActionSingle, "database": "main",
		"query": "what did we decide about the rendering pipeline", "archive": "active", "limit": 5,
	})

	if service.calls != 1 {
		t.Fatalf("service calls = %d, want exactly one; the route did not reach the service", service.calls)
	}
	if service.single.Database != "main" {
		t.Fatalf("decoded database = %q, want main", service.single.Database)
	}
	if service.single.Query != "what did we decide about the rendering pipeline" {
		t.Fatalf("decoded query = %q, want the sent text", service.single.Query)
	}
	if service.single.Archive != "active" || service.single.Limit != 5 {
		t.Fatalf("decoded options = %#v, want archive active and limit 5", service.single.RecallOptions)
	}
	if post.kind != string(KindReply) {
		t.Fatalf("reply kind = %q, want %q", post.kind, KindReply)
	}
	page := recallReplyPage(t, post)
	if page.Scope != seam.PalaceRecallScopeSingle {
		t.Fatalf("reply scope = %q, want the service's own %q", page.Scope, seam.PalaceRecallScopeSingle)
	}
}

func TestPalaceRecallManyReachesTheServiceWithEveryNamedDatabase(t *testing.T) {
	service := &recordingRecall{}
	sendRecall(t, recallDeps(t, service), map[string]any{
		"action": PalaceRecallActionMany, "databases": []string{"main", "work"}, "query": "rollback",
	})

	if service.calls != 1 {
		t.Fatalf("service calls = %d, want exactly one", service.calls)
	}
	if len(service.many.Databases) != 2 || service.many.Databases[0] != "main" || service.many.Databases[1] != "work" {
		t.Fatalf("decoded databases = %v, want the explicitly named set in order", service.many.Databases)
	}
}

// TestPalaceRecallWithoutAServiceRefuses is the nil-dependency case this file
// exists for: an unwired composition root must produce a named refusal, never an
// empty page that reads as "nothing relevant exists".
func TestPalaceRecallWithoutAServiceRefuses(t *testing.T) {
	post := sendRecall(t, recallDeps(t, nil), map[string]any{
		"action": PalaceRecallActionSingle, "database": "main", "query": "rollback",
	})

	refusal := recallRefusal(t, post)
	if refusal.Code != seam.CodeRouteUnavailable {
		t.Fatalf("refusal code = %q, want %q", refusal.Code, seam.CodeRouteUnavailable)
	}
	if refusal.SchemaVersionSeen != SchemaPalaceRecallQuery {
		t.Fatalf("refusal schema_version_seen = %q, want the query that was refused %q",
			refusal.SchemaVersionSeen, SchemaPalaceRecallQuery)
	}
}
