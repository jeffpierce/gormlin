package bridge

// route_palace_crosslink_test.go — W-native; no quarry provenance. Targeted
// regression support for the three crosslink verbs, at the value level and through
// the real Router.
//
// The failure this exists for is the one
// docs/claude-code-palace-2d-result-2026-09-22.md records twice: a landed Palace
// service with no wire to reach it. `grep -rn crosslink internal/bridge/*.go`
// returned zero matches while build, vet and every internal/palace test stayed
// green, and the crosslink contract stayed open on exactly that. A route that stops
// reaching its service does not fail to compile — it turns a working surface into a
// refusal — so each verb is asserted to REACH its service with the payload the page
// sent, and each unwired half is asserted to refuse in its own name.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingCrosslink struct {
	querySeen  seam.PalaceCrosslinkQuery
	followSeen seam.PalaceCrosslinkFollow
	queryHits  int
	followHits int
}

func (r *recordingCrosslink) QueryCrosslinks(_ context.Context,
	in seam.PalaceCrosslinkQuery) (seam.PalaceCrosslinkPage, error) {
	r.querySeen, r.queryHits = in, r.queryHits+1
	return seam.PalaceCrosslinkPage{Database: in.Database, MemoryID: in.MemoryID,
		CrosslinkRevision: 4, Total: 2, Offset: in.Offset, Limit: in.Limit,
		Rows: []seam.PalaceCrosslinkRow{{ID: 1, RelationType: "relates_to", Class: 1, ClassName: "semantic",
			Source: seam.PalaceCrosslinkEndpoint{Database: in.Database, MemoryID: in.MemoryID,
				Node: in.Database + "/memory/1", Resolved: true}}},
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true}, nil
}

func (r *recordingCrosslink) FollowCrosslinks(_ context.Context,
	in seam.PalaceCrosslinkFollow) (seam.PalaceCrosslinkFollowPage, error) {
	r.followSeen, r.followHits = in, r.followHits+1
	return seam.PalaceCrosslinkFollowPage{Database: in.Database, MemoryID: in.MemoryID,
		Scope: in.Databases, CrosslinkRevision: 4, Freshness: "current", Total: 1,
		Generations: []seam.PalaceCrosslinkGeneration{{Database: in.Database, Sequence: 3, Digest: "d3"}},
		Rows: []seam.PalaceCrosslinkRow{{ID: 1, RelationType: "relates_to",
			Target: seam.PalaceCrosslinkEndpoint{Database: "vault", MemoryID: 9,
				Node: "vault/memory/9", Resolved: false, OutOfScope: true}}},
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true}, nil
}

type recordingCrosslinkWriter struct {
	seen seam.PalaceCrosslinkMutation
	hits int
}

func (r *recordingCrosslinkWriter) MutateCrosslink(_ context.Context,
	in seam.PalaceCrosslinkMutation) (seam.PalaceCrosslinkReceipt, error) {
	r.seen, r.hits = in, r.hits+1
	return seam.PalaceCrosslinkReceipt{CommandID: in.CommandID, Action: in.Action,
		SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB, TargetID: in.TargetID,
		RelationType: in.RelationType, Class: in.Class, Added: 1, Removed: 0,
		CrosslinkRevision: 5, SavedAt: "2026-09-22T00:00:00Z"}, nil
}

// sendCommand is sendQuery's command-kind twin (route_palace_index_coverage_test.go
// owns sendQuery). A command-only schema needs a command envelope, because the
// allowlist refuses the wrong kind before any route sees it.
func sendCommand(t *testing.T, deps Deps, schema string, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": schema, "correlation_id": "corr-" + schema, "payload": payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindCommand), body)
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

func crosslinkDeps(reader seam.PalaceCrosslinkQueryService,
	writer seam.PalaceCrosslinkMutationService, graph seam.PalaceGraphContextService) Deps {
	return Deps{
		Endpoint:                &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:                   NewLanes(DefaultLaneConfig(), nil),
		PalaceCrosslink:         reader,
		PalaceCrosslinkMutation: writer,
		PalaceGraphContext:      graph,
	}
}

func replyInner(t *testing.T, post postedMessage) any {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("payload type = %T (a refusal, not a reply): %+v", post.payload, post.payload)
	}
	return outer.Inner
}

func refusal(t *testing.T, post postedMessage) bridgeErrorPayload {
	t.Helper()
	outer, ok := post.payload.(errorPayload)
	if !ok {
		t.Fatalf("payload type = %T, want a bridge error reply", post.payload)
	}
	return outer.Payload
}

func TestCrosslinkQueryReachesTheReader(t *testing.T) {
	reader := &recordingCrosslink{}
	post := sendQuery(t, crosslinkDeps(reader, nil, nil), SchemaPalaceCrosslinkQuery,
		map[string]any{"database": "witness", "memory_id": 1, "offset": 0, "limit": 25})

	if reader.queryHits != 1 {
		t.Fatalf("reader calls = %d, want exactly one; the route did not reach the service", reader.queryHits)
	}
	if reader.querySeen.Database != "witness" || reader.querySeen.MemoryID != 1 || reader.querySeen.Limit != 25 {
		t.Fatalf("decoded query = %#v, want the sent database, memory_id and limit", reader.querySeen)
	}
	page, ok := replyInner(t, post).(seam.PalaceCrosslinkPage)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceCrosslinkPage", replyInner(t, post))
	}
	// Total is exact before paging, which is the whole reason a short page is not
	// read as a complete one.
	if page.Total != 2 || page.CrosslinkRevision != 4 || len(page.Rows) != 1 {
		t.Fatalf("reply = %d total / revision %d / %d rows, want the reader's own",
			page.Total, page.CrosslinkRevision, len(page.Rows))
	}
}

func TestCrosslinkFollowCarriesTheExplicitScope(t *testing.T) {
	reader := &recordingCrosslink{}
	post := sendQuery(t, crosslinkDeps(reader, nil, nil), SchemaPalaceCrosslinkFollow,
		map[string]any{"database": "witness", "memory_id": 1, "databases": []string{"witness", "vault"}})

	if reader.followHits != 1 || reader.queryHits != 0 {
		t.Fatalf("follow hits = %d, query hits = %d; follow must not reach the query arm",
			reader.followHits, reader.queryHits)
	}
	if len(reader.followSeen.Databases) != 2 || reader.followSeen.Databases[1] != "vault" {
		t.Fatalf("scope not carried through: %#v", reader.followSeen.Databases)
	}
	page, ok := replyInner(t, post).(seam.PalaceCrosslinkFollowPage)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceCrosslinkFollowPage", replyInner(t, post))
	}
	// "not asked for" and "not there" are different facts; the endpoint the reader
	// marked out_of_scope must arrive that way and not as missing.
	if len(page.Rows) != 1 || !page.Rows[0].Target.OutOfScope || page.Rows[0].Target.Missing {
		t.Fatalf("endpoint facts did not survive the wire: %#v", page.Rows)
	}
	if len(page.Generations) != 1 || page.Generations[0].Sequence != 3 {
		t.Fatalf("follow reply lost its Generation set: %#v", page.Generations)
	}
}

func TestCrosslinkMutateReachesTheOneWriter(t *testing.T) {
	writer := &recordingCrosslinkWriter{}
	revision := 4
	post := sendCommand(t, crosslinkDeps(nil, writer, nil), SchemaPalaceCrosslinkMutate,
		map[string]any{"command_id": "cmd-1", "action": "link", "source_db": "witness", "source_id": 1,
			"target_db": "vault", "target_id": 9, "relation_type": "relates_to", "class": 1,
			"strength": 0.5, "bidirectional": false, "expected_revision": revision})

	if writer.hits != 1 {
		t.Fatalf("writer calls = %d, want exactly one", writer.hits)
	}
	if writer.seen.CommandID != "cmd-1" || writer.seen.SourceDB != "witness" || writer.seen.TargetDB != "vault" {
		t.Fatalf("decoded mutation = %#v, want the sent tuple", writer.seen)
	}
	// The revision fence is a required pointer so an omitted fence differs from
	// revision 0; it must arrive as the number the caller read, not as nil.
	if writer.seen.ExpectedRevision == nil || *writer.seen.ExpectedRevision != uint64(revision) {
		t.Fatalf("expected_revision did not survive the wire: %#v", writer.seen.ExpectedRevision)
	}
	receipt, ok := replyInner(t, post).(seam.PalaceCrosslinkReceipt)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceCrosslinkReceipt", replyInner(t, post))
	}
	if receipt.Added != 1 || receipt.CrosslinkRevision != 5 {
		t.Fatalf("receipt = %d added / revision %d, want the writer's own", receipt.Added, receipt.CrosslinkRevision)
	}
}

// The reader and the writer are separate authorities. A host with one of them
// refuses the other's verb in its own name and still serves its own.
func TestCrosslinkReaderAndWriterRefuseIndependently(t *testing.T) {
	writer := &recordingCrosslinkWriter{}
	post := sendQuery(t, crosslinkDeps(nil, writer, nil), SchemaPalaceCrosslinkQuery,
		map[string]any{"database": "witness", "memory_id": 1})
	if cause := refusal(t, post); cause.Code != seam.CodeRouteUnavailable ||
		cause.CauseType != seam.RefusalCapabilityNotWired {
		t.Errorf("unwired reader refusal = %q / %q, want %q / %q",
			cause.Code, cause.CauseType, seam.CodeRouteUnavailable, seam.RefusalCapabilityNotWired)
	}
	if writer.hits != 0 {
		t.Error("an unwired read reached the writer")
	}

	reader := &recordingCrosslink{}
	post = sendCommand(t, crosslinkDeps(reader, nil, nil), SchemaPalaceCrosslinkMutate,
		map[string]any{"command_id": "cmd-1", "action": "link", "source_db": "witness", "source_id": 1,
			"target_db": "vault", "target_id": 9, "relation_type": "relates_to", "class": 1,
			"strength": 0.5, "expected_revision": 4})
	if cause := refusal(t, post); cause.Code != seam.CodeRouteUnavailable ||
		cause.CauseType != seam.RefusalCapabilityNotWired {
		t.Errorf("unwired writer refusal = %q / %q, want %q / %q",
			cause.Code, cause.CauseType, seam.CodeRouteUnavailable, seam.RefusalCapabilityNotWired)
	}
	if reader.queryHits != 0 || reader.followHits != 0 {
		t.Error("an unwired mutation reached the reader")
	}
}

// Strict decoding at the transport edge, with this boundary's own classification: a
// malformed payload is malformed-request, and it never reaches the service.
func TestCrosslinkRefusesAnUnknownFieldAsMalformed(t *testing.T) {
	reader := &recordingCrosslink{}
	post := sendQuery(t, crosslinkDeps(reader, nil, nil), SchemaPalaceCrosslinkQuery,
		map[string]any{"database": "witness", "memory_id": 1, "class": 1})
	if reader.queryHits != 0 {
		t.Fatal("an unknown field reached the reader")
	}
	cause := refusal(t, post)
	if cause.Code != seam.CodeProtocolUnqualified || cause.CauseType != seam.RefusalMalformedRequest {
		t.Errorf("refusal = %q / %q, want %q / %q", cause.Code, cause.CauseType,
			seam.CodeProtocolUnqualified, seam.RefusalMalformedRequest)
	}
}

// Kind registration, which the allowlist enforces before any route runs: the two
// reads are queries and never commands, and the mutation is a command and never a
// query. palace-crosslink.v1.md names them that way and nothing else does.
func TestCrosslinkVerbsAreRegisteredForOneKindEach(t *testing.T) {
	for _, read := range []string{SchemaPalaceCrosslinkQuery, SchemaPalaceCrosslinkFollow} {
		if !KnownSchema(KindQuery, read) || !KnownSchema(KindReply, read) {
			t.Errorf("%s is not registered as a query with a reply", read)
		}
		if KnownSchema(KindCommand, read) || KnownSchema(KindEvent, read) {
			t.Errorf("%s is registered for a kind it is not: it is a query", read)
		}
	}
	if !KnownSchema(KindCommand, SchemaPalaceCrosslinkMutate) ||
		!KnownSchema(KindReply, SchemaPalaceCrosslinkMutate) {
		t.Error("the crosslink mutation is not registered as a command with a reply")
	}
	if KnownSchema(KindQuery, SchemaPalaceCrosslinkMutate) ||
		KnownSchema(KindEvent, SchemaPalaceCrosslinkMutate) {
		t.Error("the crosslink mutation is registered for a kind it is not: it is a command")
	}
}
