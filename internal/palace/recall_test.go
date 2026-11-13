package palace

// recall_test.go — targeted regression support for the recall join, kept
// because two of its behaviours would be expensive to get wrong and are
// invisible from a passing build: the archive rule (a foundational
// memory the operator archived must stay out of an active-only pool) and the
// contract's insistence that an empty page with a reason code is a successful
// no-answer rather than an error. It is not the witness; the witness is a
// recall run from Admin › Memory › Memory Bank with the full stage trace.
//
// The pipeline runs here with no embedder, which is the contract's own
// degraded_no_embedding path: the dense arm cannot run, fusion and the gate
// still run over the lexical and exact-anchor arms, and the page says so.

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func recallTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		subject      string
		content      string
		foundational bool
		archived     bool
	}{
		{subject: "roadmap rendering pipeline", content: "the rendering pipeline roadmap for the shell"},
		{subject: "rendering pipeline retirement", content: "retired notes about the rendering pipeline", foundational: true, archived: true},
		{subject: "unrelated kitchen inventory", content: "flour sugar salt"},
	}
	for i, row := range rows {
		mutation := seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("seed-%d", i), Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: row.subject, Content: row.content,
				Foundational: row.foundational, Archived: row.archived}}
		if _, err := store.MutateMemory(ctx, mutation); err != nil {
			t.Fatal(err)
		}
	}
	return store, ctx
}

func recallTestService(store *Store) *RecallService {
	return NewRecallService(store, nil, nil, nil, slog.Default())
}

func recallSubjects(page seam.PalaceRecallPage) []string {
	subjects := make([]string, 0, len(page.Results))
	for _, item := range page.Results {
		subjects = append(subjects, item.Memory.Subject)
	}
	return subjects
}

func recallContainsSubject(page seam.PalaceRecallPage, want string) bool {
	for _, item := range page.Results {
		if item.Memory.Subject == want {
			return true
		}
	}
	return false
}

// TestRecallArchivedFoundationalStaysOutOfActivePool is the archive rule's
// visible effect: the earlier implementation kept an archived memory when it was foundational, and this
// pipeline does not.
func TestRecallArchivedFoundationalStaysOutOfActivePool(t *testing.T) {
	store, ctx := recallTestStore(t)
	service := recallTestService(store)
	const archivedSubject = "rendering pipeline retirement"

	active, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if recallContainsSubject(active, archivedSubject) {
		t.Fatalf("an archived foundational memory reached an active-only pool: %v", recallSubjects(active))
	}

	all, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 10, Archive: seam.PalaceRecallArchiveAll}})
	if err != nil {
		t.Fatal(err)
	}
	if !recallContainsSubject(all, archivedSubject) {
		t.Fatalf("archive=all did not return the archived foundational memory: %v", recallSubjects(all))
	}
}

// TestRecallDegradedPageNamesItsArmsAndGeneration pins the two things a
// consumer cannot recover on its own: which arms actually ran, and which
// Generation the page was computed from.
func TestRecallDegradedPageNamesItsArmsAndGeneration(t *testing.T) {
	store, ctx := recallTestStore(t)
	service := recallTestService(store)
	page, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Degradation == nil || page.Degradation.Mode != seam.PalaceRecallDegradedNoEmbedding {
		t.Fatalf("a recall with no embedder did not report degraded_no_embedding: %+v", page.Degradation)
	}
	if len(page.Degradation.Arms) != 2 || page.Degradation.Arms[0] != RetrievalArmBM25F ||
		page.Degradation.Arms[1] != RetrievalArmExactAnchor {
		t.Fatalf("degraded arms = %v, want [bm25f exact_anchor]", page.Degradation.Arms)
	}
	if page.SearchMethod != "keyword" {
		t.Fatalf("search method = %q, want keyword with no query vector", page.SearchMethod)
	}
	current, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Generations) != 1 || page.Generations[0].Database != "main" ||
		page.Generations[0].Digest != current.Digest || page.Generations[0].Sequence != current.Sequence {
		t.Fatalf("page generations = %+v, want the current generation of main (%+v)", page.Generations, current)
	}
	if page.Scope != seam.PalaceRecallScopeSingle {
		t.Fatalf("scope = %q, want %q", page.Scope, seam.PalaceRecallScopeSingle)
	}
	for _, item := range page.Results {
		if item.Scope != seam.PalaceRecallScopeSingle || item.ScopeWarning == "" || item.GateReasonCode == "" {
			t.Fatalf("an item was forwardable without its scope warning or gate reason: %+v", item)
		}
	}
}

// TestRecallNoAnswerIsNotAnError covers the contract's "an empty accepted set
// with a reason code is a successful no-answer outcome, not an error."
func TestRecallNoAnswerIsNotAnError(t *testing.T) {
	store, ctx := recallTestStore(t)
	service := recallTestService(store)
	page, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "zzzzq nonexistent phrase", Limit: 10}})
	if err != nil {
		t.Fatalf("an honest no-answer recall returned an error: %v", err)
	}
	if page.Count != 0 || len(page.Results) != 0 {
		t.Fatalf("a query matching nothing returned %d results: %v", page.Count, recallSubjects(page))
	}
	if page.GateReasonCode == "" {
		t.Fatal("an empty page carried no gate reason code")
	}
}

// TestRecallAdmissionRefusesBeforeAcquiringAView covers stage 0: an invalid
// request is a refusal, and it happens before any snapshot is read.
func TestRecallAdmissionRefusesBeforeAcquiringAView(t *testing.T) {
	service := NewRecallService(nil, nil, nil, nil, slog.Default())
	ctx := context.Background()
	cases := []struct {
		name    string
		request seam.PalaceRecallSingleRequest
	}{
		{name: "empty query", request: seam.PalaceRecallSingleRequest{Database: "main"}},
		{name: "limit too large", request: seam.PalaceRecallSingleRequest{Database: "main",
			RecallOptions: seam.RecallOptions{Query: "x", Limit: seam.PalaceRecallMaxLimit + 1}}},
		{name: "unknown archive", request: seam.PalaceRecallSingleRequest{Database: "main",
			RecallOptions: seam.RecallOptions{Query: "x", Archive: "everything"}}},
		{name: "no database", request: seam.PalaceRecallSingleRequest{
			RecallOptions: seam.RecallOptions{Query: "x"}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := service.RecallSingle(ctx, testCase.request); err == nil {
				t.Fatal("an invalid recall request was admitted")
			}
		})
	}
}

// TestRecallManyRefusesUnnamedOrRepeatedDatabases covers the identity rule:
// databases are always explicitly named, at most 16, and nothing enumerates the
// catalog.
func TestRecallManyRefusesUnnamedOrRepeatedDatabases(t *testing.T) {
	service := NewRecallService(nil, nil, nil, nil, slog.Default())
	ctx := context.Background()
	options := seam.RecallOptions{Query: "rendering pipeline"}
	if _, err := service.RecallMany(ctx, seam.PalaceRecallManyRequest{RecallOptions: options}); err == nil {
		t.Fatal("a multi-database recall with no named database was admitted")
	}
	if _, err := service.RecallMany(ctx, seam.PalaceRecallManyRequest{
		Databases: []string{"main", "main"}, RecallOptions: options}); err == nil {
		t.Fatal("a multi-database recall naming the same database twice was admitted")
	}
	too := make([]string, seam.PalaceRecallMaxDatabases+1)
	for i := range too {
		too[i] = fmt.Sprintf("db-%d", i)
	}
	if _, err := service.RecallMany(ctx, seam.PalaceRecallManyRequest{
		Databases: too, RecallOptions: options}); err == nil {
		t.Fatal("a multi-database recall over more than the maximum databases was admitted")
	}
}

// TestRecallManyFusesGloballyAcrossNamedDatabases covers the cross-database
// page: every Generation it read, the global scope on every item, and the rule
// that a memory ID is unique only inside one database.
func TestRecallManyFusesGloballyAcrossNamedDatabases(t *testing.T) {
	store, ctx := recallTestStore(t)
	store.mu.Lock()
	createErr := store.createLocked("second", "recall test database")
	store.mu.Unlock()
	if createErr != nil {
		t.Fatal(createErr)
	}
	mutation := seam.PalaceMemoryMutation{CommandID: "second-0", Database: "second", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "rendering pipeline elsewhere",
			Content: "another rendering pipeline note"}}
	if _, err := store.MutateMemory(ctx, mutation); err != nil {
		t.Fatal(err)
	}
	page, err := recallTestService(store).RecallMany(ctx, seam.PalaceRecallManyRequest{
		Databases:     []string{"main", "second"},
		RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Scope != seam.PalaceRecallScopeMulti {
		t.Fatalf("scope = %q, want %q", page.Scope, seam.PalaceRecallScopeMulti)
	}
	if len(page.Generations) != 2 {
		t.Fatalf("a two-database page carried %d generations", len(page.Generations))
	}
	found := map[string]bool{}
	for _, item := range page.Results {
		if item.Scope != seam.PalaceRecallScopeMulti || item.Database == "" {
			t.Fatalf("a cross-database item lost its scope or database identity: %+v", item)
		}
		found[item.Database] = true
	}
	if !found["main"] || !found["second"] {
		t.Fatalf("global fusion elected local winners instead of merging: %v", recallSubjects(page))
	}
}
