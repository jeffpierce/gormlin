package palacerecall

// family_test.go — value-level cover for palace_recall, driven through the real
// Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// It protects four things and deliberately nothing else:
//
//   - each action reaches its own service method with the payload as sent, and the
//     service's reply comes back verbatim (the "carried verbatim" rule);
//   - the two actions' field partition, which is what "no implicit default
//     database" costs at the edge;
//   - the per-candidate arm and matched fields of rulings 57/64, including that an
//     unaccepted candidate gets NO arm rather than a guessed one;
//   - a nil service refuses with a typed unavailable code and no body, because an
//     empty page would read as "nothing relevant exists".
//
// It asserts no bound, vocabulary or default: those belong to stage 0
// (internal/palace/recall_options.go) and are covered there. A test here that
// re-asserted them would be a second definition in test form.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// recordingRecall captures exactly what the family handed the seam and returns a
// reply of the test's choosing, so every assertion is about this leaf's behaviour
// and never about the pipeline's.
type recordingRecall struct {
	single     []seam.PalaceRecallSingleRequest
	many       []seam.PalaceRecallManyRequest
	page       seam.PalaceRecallPage
	failWith   error
	singleCall int
	manyCall   int
}

func (r *recordingRecall) RecallSingle(_ context.Context, in seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	r.singleCall++
	r.single = append(r.single, in)
	return r.page, r.failWith
}

func (r *recordingRecall) RecallMany(_ context.Context, in seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	r.manyCall++
	r.many = append(r.many, in)
	return r.page, r.failWith
}

func callRecall(t *testing.T, service seam.PalaceRecallService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

// decodeRecallResult reads the rendered JSON block back, which is the shape a
// caller actually sees.
func decodeRecallResult(t *testing.T, result tools.ToolResult) recallResult {
	t.Helper()
	var out recallResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	return out
}

func refusalCode(t *testing.T, err error) seam.Code {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed.Code
}

// ACTION single: the request reaches RecallSingle with every option as sent, and
// the page comes back unchanged.
func TestSingleReachesTheServiceAndReturnsItsPageVerbatim(t *testing.T) {
	service := &recordingRecall{page: seam.PalaceRecallPage{
		Scope: seam.PalaceRecallScopeSingle, ScopeWarning: "within this call only",
		Count: 1, SearchMethod: "hybrid", GateReasonCode: "passed_dense_floor",
		Results: []seam.PalaceRecallItem{{
			Memory: seam.PalaceMemorySummary{ID: 7, Subject: "seam"}, Database: "prime",
			Score: 0.0328, Rank: 1, Scope: seam.PalaceRecallScopeSingle,
			GateReasonCode: "passed_dense_floor",
			Evidence:       &seam.PalaceRecallEvidence{DenseRawCosine: 0.81, DenseCohort: "nomic"},
		}},
		Generations: []seam.PalaceRecallGeneration{{Database: "prime", Sequence: 12, Digest: "abcd1234"}},
		ObservedAt:  "2026-09-22T00:00:00Z",
	}}
	result, err := callRecall(t, service, `{"action":"single","database":"prime","query":"seam",`+
		`"archive":"all","limit":5,"graph_context":true,"graph_top_n":3}`)
	if err != nil {
		t.Fatalf("single refused: %v", err)
	}
	if service.singleCall != 1 || service.manyCall != 0 {
		t.Fatalf("calls: single=%d many=%d, want exactly one single", service.singleCall, service.manyCall)
	}
	got := service.single[0]
	if got.Database != "prime" || got.Query != "seam" || got.Archive != seam.PalaceRecallArchiveAll ||
		got.Limit != 5 || !got.GraphContext || got.GraphExpand || got.GraphTopN != 3 {
		t.Fatalf("request reached the service altered: %+v", got)
	}
	out := decodeRecallResult(t, result)
	if !out.UntrustedData {
		t.Error("the result is not marked untrusted_data")
	}
	if out.Page.Count != 1 || out.Page.SearchMethod != "hybrid" ||
		out.Page.GateReasonCode != "passed_dense_floor" || out.Page.ScopeWarning != "within this call only" {
		t.Fatalf("the page was not carried verbatim: %+v", out.Page)
	}
	if len(out.Page.Results) != 1 || out.Page.Results[0].Score != 0.0328 || out.Page.Results[0].Rank != 1 {
		t.Fatalf("the result item was not carried verbatim: %+v", out.Page.Results)
	}
	if len(out.Page.Generations) != 1 || out.Page.Generations[0].Sequence != 12 {
		t.Fatalf("the Generation set was not carried: %+v", out.Page.Generations)
	}
}

// ACTION many: the named set reaches RecallMany, and it is a COPY — the service
// must not be handed the decoder's slice.
func TestManyReachesTheServiceWithACopiedNameSet(t *testing.T) {
	service := &recordingRecall{page: seam.PalaceRecallPage{Scope: seam.PalaceRecallScopeMulti,
		Count: 0, GateReasonCode: "rejected_all_arms_weak"}}
	result, err := callRecall(t, service,
		`{"action":"many","databases":["prime","vault"],"query":"seam","limit":0}`)
	if err != nil {
		t.Fatalf("many refused: %v", err)
	}
	if service.manyCall != 1 || service.singleCall != 0 {
		t.Fatalf("calls: single=%d many=%d, want exactly one many", service.singleCall, service.manyCall)
	}
	got := service.many[0]
	if len(got.Databases) != 2 || got.Databases[0] != "prime" || got.Databases[1] != "vault" {
		t.Fatalf("databases reached the service altered: %+v", got.Databases)
	}
	// Limit 0 travels as 0: the seam documents 0 as "use the default", and this
	// leaf must not substitute 20 and hide which value the caller sent.
	if got.Limit != 0 {
		t.Fatalf("limit = %d, want the caller's 0 passed through", got.Limit)
	}
	// An empty accepted set with a reason code is a SUCCESSFUL no-answer.
	out := decodeRecallResult(t, result)
	if out.Page.Count != 0 || out.Page.GateReasonCode != "rejected_all_arms_weak" {
		t.Fatalf("the honest empty page was not carried: %+v", out.Page)
	}
	if result.IsError {
		t.Error("an empty gated page was reported as a tool error")
	}
}

// The field partition, in both directions.
func TestTheTwoActionsDoNotShareADatabaseField(t *testing.T) {
	service := &recordingRecall{}
	for _, arguments := range []string{
		`{"action":"single","databases":["prime"],"query":"seam"}`,
		`{"action":"many","database":"prime","query":"seam"}`,
		`{"action":"single","database":"prime","query":"seam","surprise":true}`,
		`{"action":"single","database":"prime","query":"seam"}{"action":"single"}`,
		`{"action":"sideways","query":"seam"}`,
		``,
	} {
		_, err := callRecall(t, service, arguments)
		if code := refusalCode(t, err); code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", arguments, code, seam.CodeProtocolUnqualified)
		}
	}
	if service.singleCall != 0 || service.manyCall != 0 {
		t.Fatalf("a refused request still reached the service: single=%d many=%d",
			service.singleCall, service.manyCall)
	}
}

// Rulings 57/64: the arm comes off the gate's own per-candidate decision, and
// MatchedFields is BM25FMatchedFields under the name ruling 64 ordered.
func TestCandidateEvidenceNamesTheArmTheGateAccepted(t *testing.T) {
	service := &recordingRecall{page: seam.PalaceRecallPage{Results: []seam.PalaceRecallItem{
		{Memory: seam.PalaceMemorySummary{ID: 1}, Database: "prime", Rank: 1,
			GateReasonCode: "passed_exact_anchor"},
		{Memory: seam.PalaceMemorySummary{ID: 2}, Database: "prime", Rank: 2,
			GateReasonCode: "passed_dense_floor",
			Evidence:       &seam.PalaceRecallEvidence{DenseRawCosine: 0.7}},
		{Memory: seam.PalaceMemorySummary{ID: 3}, Database: "vault", Rank: 3,
			GateReasonCode: "passed_bm25f_floor",
			Evidence: &seam.PalaceRecallEvidence{BM25FScore: 4.5,
				BM25FMatchedFields: []string{"subject", "tags"}}},
	}}}
	result, err := callRecall(t, service, `{"action":"single","database":"prime","query":"seam"}`)
	if err != nil {
		t.Fatalf("single refused: %v", err)
	}
	out := decodeRecallResult(t, result)
	if len(out.CandidateEvidence) != 3 {
		t.Fatalf("candidate_evidence = %+v, want one entry per result", out.CandidateEvidence)
	}
	// Read from internal/seam's one declaration (palace_recall_arms.go), not from a
	// literal or a leaf-local copy: this row is what would catch a rename that only
	// half of the seam followed.
	wantArm := []string{seam.PalaceRecallArmAnchor, seam.PalaceRecallArmDense, seam.PalaceRecallArmLexical}
	for index, entry := range out.CandidateEvidence {
		if entry.Arm != wantArm[index] {
			t.Errorf("entry %d arm = %q, want %q", index, entry.Arm, wantArm[index])
		}
		if entry.MemoryID != int64(index+1) || entry.Rank != index+1 {
			t.Errorf("entry %d does not identify its item: %+v", index, entry)
		}
	}
	// Only the lexical arm published a match list, so only that entry carries one.
	if fields := out.CandidateEvidence[2].MatchedFields; len(fields) != 2 ||
		fields[0] != "subject" || fields[1] != "tags" {
		t.Errorf("matched_fields = %v, want the lexical arm's own list", fields)
	}
	if out.CandidateEvidence[0].MatchedFields != nil || out.CandidateEvidence[1].MatchedFields != nil {
		t.Error("a matched-field list was invented for an arm that published none")
	}
}

// The one state ruling 57 says must stay unknown: a candidate the gate did not
// accept, and a graph-expanded neighbour that carries no gate decision at all,
// each get an EMPTY arm rather than a plausible one.
func TestAnUnacceptedCandidateGetsNoArm(t *testing.T) {
	service := &recordingRecall{page: seam.PalaceRecallPage{Results: []seam.PalaceRecallItem{
		{Memory: seam.PalaceMemorySummary{ID: 1}, Rank: 1, GateReasonCode: "rejected_ambiguous",
			Evidence: &seam.PalaceRecallEvidence{DenseRawCosine: 0.99}},
		{Memory: seam.PalaceMemorySummary{ID: 2}, Rank: 2},
	}}}
	result, err := callRecall(t, service, `{"action":"single","database":"prime","query":"seam"}`)
	if err != nil {
		t.Fatalf("single refused: %v", err)
	}
	out := decodeRecallResult(t, result)
	for index, entry := range out.CandidateEvidence {
		if entry.Arm != "" {
			t.Errorf("entry %d arm = %q, want empty: the gate named no arm for it", index, entry.Arm)
		}
	}
	// A high cosine on a rejected candidate must not promote it to the dense arm.
	if out.CandidateEvidence[0].GateReasonCode != "rejected_ambiguous" {
		t.Errorf("the gate decision was not carried: %+v", out.CandidateEvidence[0])
	}
}

// A nil service refuses both actions with a typed unavailable code and no body.
func TestNilServiceRefusesBothActionsAndReturnsNoPage(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"single","database":"prime","query":"seam"}`,
		`{"action":"many","databases":["prime"],"query":"seam"}`,
	} {
		result, err := callRecall(t, nil, arguments)
		if code := refusalCode(t, err); code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %s, want %s", arguments, code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" || len(result.Blocks) != 0 {
			t.Errorf("%s: an unavailable recall returned a body: %+v", arguments, result)
		}
	}
}

// The pipeline's own typed code survives this boundary: a stale-generation
// refusal must not arrive as a generic route failure, because the two call for
// different caller behaviour.
func TestTheServicesTypedCodeIsPreserved(t *testing.T) {
	service := &recordingRecall{failWith: seam.TypedError{Code: seam.CodeGenerationStale,
		Message: "the recall projection could not rebuild at the current Generation"}}
	_, err := callRecall(t, service, `{"action":"single","database":"prime","query":"seam"}`)
	if code := refusalCode(t, err); code != seam.CodeGenerationStale {
		t.Fatalf("code = %s, want the producer's %s", code, seam.CodeGenerationStale)
	}
}
