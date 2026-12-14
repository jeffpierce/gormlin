package palacememory_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

type mutationResult struct {
	MemoryID int64 `json:"memory_id"`
}
type editCopyResult struct {
	Database           string `json:"database"`
	MemoryID           int64  `json:"memory_id"`
	EditsApplied       int    `json:"edits_applied"`
	ContentBytesBefore int    `json:"content_bytes_before"`
	ContentBytesAfter  int    `json:"content_bytes_after"`
	PriorVersion       string `json:"prior_version"`
	EmbeddingState     string `json:"embedding_state"`
}
type getResult struct {
	Memory seam.PalaceMemory `json:"memory"`
}
type queryResult struct {
	Total int `json:"total"`
}

// This probe goes through the provider-visible registration and the real Palace store.
func TestMemoryEditAndCopyForwardRegisteredToolProbe(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))) // the per-append journal line is DEBUG (683fbdaa1)
	defer slog.SetDefault(old)
	dir := t.TempDir()
	store, err := palace.Open(context.Background(), dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	registry := tools.NewRegistry(tools.AllowAllLocal{})
	palacememory.Register(registry, store)
	if err := toolspalace.Register(registry); err != nil {
		t.Fatal(err)
	}
	defs := registry.Definitions()
	var modelDefinition *tools.ToolDefinition
	for i := range defs {
		if defs[i].Name == toolspalace.FamilyName {
			modelDefinition = &defs[i]
		}
	}
	if modelDefinition == nil || !strings.Contains(string(modelDefinition.InputSchema), `"edit"`) || !strings.Contains(string(modelDefinition.InputSchema), `"copy_forward"`) || !strings.Contains(modelDefinition.Description, "copy_forward") {
		t.Fatalf("assembled Palace schema/description lacks new actions: %+v", defs)
	}
	var next int
	call := func(raw string) tools.ToolResult {
		t.Helper()
		next++
		arguments := json.RawMessage(fmt.Sprintf(`{"area":"memory","request":%s}`, raw))
		got, runErr := registry.Run(context.Background(), tools.ToolCall{ID: fmt.Sprintf("probe-%d", next), Name: toolspalace.FamilyName, Arguments: arguments})
		if runErr != nil {
			t.Fatal(runErr)
		}
		return got
	}
	decode := func(result tools.ToolResult, target any) {
		t.Helper()
		if result.IsError {
			t.Fatalf("tool refusal: %s", result.Content)
		}
		if len(result.Blocks) != 1 || result.Blocks[0].Type != tools.BlockTypeJSON {
			t.Fatalf("tool response blocks=%+v", result.Blocks)
		}
		if err := json.Unmarshal(result.Blocks[0].Data, target); err != nil {
			t.Fatal(err)
		}
	}
	var catalog struct {
		Databases []seam.PalaceDatabase `json:"databases"`
	}
	decode(call(`{"action":"databases"}`), &catalog)
	if len(catalog.Databases) == 0 {
		t.Fatal("databases returned no catalog entries")
	}
	var saved mutationResult
	decode(call(`{"action":"save","database":"main","memory":{"subject":"copy probe","memory_type":"note","content":"alpha middle omega"}}`), &saved)
	id := saved.MemoryID
	var edited editCopyResult
	decode(call(fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"alpha","replace":"ALPHA"},{"search":"omega","replace":"OMEGA"}]}`, id)), &edited)
	if edited.MemoryID != id || edited.EditsApplied != 2 || edited.ContentBytesBefore != 18 || edited.ContentBytesAfter != 18 || edited.PriorVersion == "" || edited.EmbeddingState != "queued" {
		t.Fatalf("edit receipt=%+v", edited)
	}
	var read getResult
	decode(call(fmt.Sprintf(`{"action":"get","database":"main","memory_id":%d}`, id)), &read)
	if read.Memory.Content != "ALPHA middle OMEGA" {
		t.Fatalf("edited get=%q", read.Memory.Content)
	}
	// Copying 48 KiB uses only the id on the tool wire; the bytes are checked at the far side.
	large := strings.Repeat("copy-byte-", 4800)
	var largeSaved mutationResult
	decode(call(fmt.Sprintf(`{"action":"save","database":"main","memory":{"subject":"large copy probe","memory_type":"note","content":%q,"keywords":["large-key"],"tags":["large-tag"]}}`, large)), &largeSaved)
	var copied editCopyResult
	decode(call(fmt.Sprintf(`{"action":"copy_forward","database":"main","memory_id":%d}`, largeSaved.MemoryID)), &copied)
	if copied.MemoryID == 0 || copied.MemoryID == largeSaved.MemoryID || copied.ContentBytesAfter != len([]byte(large)) || copied.PriorVersion == "" || copied.EmbeddingState != "queued" {
		t.Fatalf("copy receipt=%+v", copied)
	}
	var copyRead getResult
	decode(call(fmt.Sprintf(`{"action":"get","database":"main","memory_id":%d}`, copied.MemoryID)), &copyRead)
	if copyRead.Memory.Content != large || copyRead.Memory.Subject != "large copy probe" || copyRead.Memory.MemoryType != "note" || len(copyRead.Memory.Keywords) != 1 || copyRead.Memory.Keywords[0] != "large-key" || len(copyRead.Memory.Tags) != 1 || copyRead.Memory.Tags[0] != "large-tag" {
		t.Fatal("copy-forward did not preserve the large memory fields byte-for-byte")
	}
	graph, err := store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "main", MemoryID: copied.MemoryID, Direction: "outgoing", Limit: 10})
	if err != nil || len(graph.Edges) != 1 || graph.Edges[0].Target.ID != largeSaved.MemoryID || graph.Edges[0].RelationType != string(palace.RelationSupersedes) {
		t.Fatalf("copy lineage graph=%+v err=%v", graph, err)
	}
	authority := palace.NewAuthorityProjection(store, slog.Default())
	recall := palace.NewRecallService(store, nil, authority, authority, slog.Default())
	page, err := recall.RecallSingle(context.Background(), seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: seam.RecallOptions{Query: "large copy probe", Limit: 10}})
	if err != nil {
		t.Fatalf("current recall after copy_forward: %v", err)
	}
	copyRecalled := false
	for _, item := range page.Results {
		copyRecalled = copyRecalled || item.Memory.ID == copied.MemoryID
		if item.Memory.ID == largeSaved.MemoryID {
			t.Fatalf("current recall returned superseded source %d", largeSaved.MemoryID)
		}
	}
	if !copyRecalled {
		t.Fatalf("current recall did not return copy head %d: %+v", copied.MemoryID, page.Results)
	}

	for _, tc := range []struct{ name, raw, want string }{
		{"absent search", fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"absent","replace":"x"}]}`, id), "edit 1 search matched zero times"},
		{"multiple search", fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"copy-byte-","replace":"x"}]}`, largeSaved.MemoryID), "edit 1 search matched 4800 times"},
		{"second of three is atomic", fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"ALPHA","replace":"changed"},{"search":"missing","replace":"x"},{"search":"OMEGA","replace":"changed"}]}`, id), "edit 2 search matched zero times"},
		{"missing id", `{"action":"edit","database":"main","memory_id":999999,"edits":[{"search":"x","replace":"y"}]}`, "does not exist"},
		{"missing copy source", `{"action":"copy_forward","database":"main","memory_id":999999}`, "memory 999999 does not exist"},
		{"empty result", fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"ALPHA middle OMEGA"}]}`, id), "edit result would be empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := call(tc.raw)
			if !res.IsError || !strings.Contains(res.Content, tc.want) {
				t.Fatalf("refusal=%q want %q", res.Content, tc.want)
			}
			t.Logf("observed refusal %s: %s", tc.name, res.Content)
		})
	}
	for _, raw := range []string{`{"action":"edit","database":"main","edits":[{"search":"x","replace":"y"}]}`, `{"action":"copy_forward","database":"main"}`} {
		res := call(raw)
		if !res.IsError || !strings.Contains(res.Content, string(seam.CodeProtocolUnqualified)) {
			t.Fatalf("missing memory_id refusal=%q: %s", res.Content, raw)
		}
	}
	var unchanged getResult
	decode(call(fmt.Sprintf(`{"action":"get","database":"main","memory_id":%d}`, id)), &unchanged)
	if unchanged.Memory.Content != "ALPHA middle OMEGA" {
		t.Fatalf("failed sequence partially wrote: %q", unchanged.Memory.Content)
	}
	fullContent := strings.Repeat("q", seam.PalaceMemoryMaxContentBytes-1) + "x"
	var fullSaved mutationResult
	decode(call(fmt.Sprintf(`{"action":"save","database":"main","memory":{"subject":"size cap probe","content":%q}}`, fullContent)), &fullSaved)
	tooLarge := strings.Repeat("z", seam.PalaceMemoryMaxContentBytes)
	largeRefusal := call(fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"x","replace":%q}]}`, fullSaved.MemoryID, tooLarge))
	if !largeRefusal.IsError || !strings.Contains(largeRefusal.Content, "exceeds the 8 MiB content limit") {
		t.Fatalf("size refusal=%q", largeRefusal.Content)
	}
	var archived mutationResult
	decode(call(`{"action":"save","database":"main","memory":{"subject":"archived probe","memory_type":"note","content":"archived text","keywords":["keep-keyword"],"tags":["keep-tag"],"foundational":true,"archived":true}}`), &archived)
	var archivedEdit editCopyResult
	decode(call(fmt.Sprintf(`{"action":"edit","database":"main","memory_id":%d,"edits":[{"search":"text","replace":"changed"}]}`, archived.MemoryID)), &archivedEdit)
	decode(call(fmt.Sprintf(`{"action":"get","database":"main","memory_id":%d}`, archived.MemoryID)), &read)
	if !read.Memory.Archived || read.Memory.Content != "archived changed" || read.Memory.Subject != "archived probe" || read.Memory.MemoryType != "note" || !read.Memory.Foundational || len(read.Memory.Keywords) != 1 || read.Memory.Keywords[0] != "keep-keyword" || len(read.Memory.Tags) != 1 || read.Memory.Tags[0] != "keep-tag" {
		t.Fatalf("archived edit result=%+v", read.Memory)
	}
	if err := store.EnsureAgentsDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	seed, err := store.Set(context.Background(), palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:copy-guard", Content: "name: \"Copy Guard\"\nenabled: true\n"})
	if err != nil {
		t.Fatal(err)
	}
	guardRefusal := call(fmt.Sprintf(`{"action":"copy_forward","database":"agents","memory_id":%d}`, seed.ID))
	if !guardRefusal.IsError || !strings.Contains(guardRefusal.Content, string(seam.CodeAgentProtected)) {
		t.Fatalf("agent_def copy refusal=%q", guardRefusal.Content)
	}
	// Existing sibling actions remain live on the same registered tool.
	var queried queryResult
	decode(call(`{"action":"query","database":"main","text":"probe"}`), &queried)
	if queried.Total == 0 {
		t.Fatal("query returned no saved probe memories")
	}
	var spare mutationResult
	decode(call(`{"action":"save","database":"main","memory":{"subject":"delete probe","content":"delete me"}}`), &spare)
	decode(call(fmt.Sprintf(`{"action":"delete","database":"main","memory_id":%d}`, spare.MemoryID)), &spare)
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if strings.Contains(line, "ALPHA") || strings.Contains(line, "copy-byte-") {
			t.Fatalf("memory text leaked into log: %s", line)
		}
	}
	var editReceipts, copyReceipts int
	causes := map[string]bool{}
	var allCauses strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log is not JSON: %v", err)
		}
		if record["msg"] == "Palace memory tool receipt" && record["receipt"] == true {
			t.Logf("observed receipt log: %s", line)
			if record["action"] == "edit" {
				editReceipts++
			}
			if record["action"] == "copy_forward" {
				copyReceipts++
			}
			// module: the diag handler WARNs 'diagnostic record missing module attribute' for a record without one
			// (gormlin_bugs:491, seen 17:52:51 PT 2026-11-30 on every edit and copy_forward).
			if record["module"] != "tools" || record["family"] != palacememory.FamilyName {
				t.Fatalf("receipt lacks module=tools family=%s: %s", palacememory.FamilyName, line)
			}
			for _, key := range []string{"database", "memory_id", "new_memory_id", "edits_applied", "content_bytes_before", "content_bytes_after", "prior_version"} {
				if _, ok := record[key]; !ok {
					t.Fatalf("receipt lacks %s: %s", key, line)
				}
			}
		}
		if record["msg"] == "Palace memory tool refusal" {
			t.Logf("observed refusal log: %s", line)
			if record["level"] != "WARN" || record["cause"] == nil {
				t.Fatalf("refusal is not WARN with cause: %s", line)
			}
			causes[fmt.Sprint(record["cause"])] = true
			allCauses.WriteString(fmt.Sprint(record["cause"]))
			allCauses.WriteByte('\n')
		}
	}
	if editReceipts != 2 || copyReceipts != 1 {
		t.Fatalf("tool receipts edit=%d copy=%d", editReceipts, copyReceipts)
	}
	for _, cause := range []string{"edit_search_match", "memory_not_found", "edit_empty_result", "edit_memory_id_required", "copy_forward_memory_id_required", "edit_size_limit", "agent_def_exists"} {
		found := causes[cause] || strings.Contains(allCauses.String(), cause)
		if !found {
			t.Errorf("missing refusal log cause %q; observed: %s", cause, allCauses.String())
		}
	}
	if !strings.Contains(logs.String(), `"operation":"append"`) {
		t.Fatal("store journal append receipt was not observed")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := palace.Open(context.Background(), dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	current, err := reopened.ReadMemory(context.Background(), "main", id)
	if err != nil || current.Content != "ALPHA middle OMEGA" {
		t.Fatalf("reopened edited memory=%q err=%v", current.Content, err)
	}
	persistedCopy, err := reopened.ReadMemory(context.Background(), "main", copied.MemoryID)
	if err != nil || persistedCopy.Content != large {
		t.Fatalf("reopened copy bytes=%d err=%v", len([]byte(persistedCopy.Content)), err)
	}
	persistedGraph, err := reopened.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "main", MemoryID: largeSaved.MemoryID, Direction: "outgoing", Limit: 10})
	if err != nil || len(persistedGraph.Edges) != 0 {
		t.Fatalf("reopened copy lineage=%+v err=%v", persistedGraph, err)
	}
	persistedGraph, err = reopened.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "main", MemoryID: copied.MemoryID, Direction: "outgoing", Limit: 10})
	if err != nil || len(persistedGraph.Edges) != 1 || persistedGraph.Edges[0].Target.ID != largeSaved.MemoryID {
		t.Fatalf("reopened canonical copy lineage=%+v err=%v", persistedGraph, err)
	}
	authority = palace.NewAuthorityProjection(reopened, slog.Default())
	recall = palace.NewRecallService(reopened, nil, authority, authority, slog.Default())
	page, err = recall.RecallSingle(context.Background(), seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: seam.RecallOptions{Query: "large copy probe", Limit: 10}})
	if err != nil {
		t.Fatalf("current recall after reopen: %v", err)
	}
	copyRecalled = false
	for _, item := range page.Results {
		copyRecalled = copyRecalled || item.Memory.ID == copied.MemoryID
		if item.Memory.ID == largeSaved.MemoryID {
			t.Fatalf("current recall after reopen returned superseded source %d", largeSaved.MemoryID)
		}
	}
	if !copyRecalled {
		t.Fatalf("current recall after reopen did not return copy head %d: %+v", copied.MemoryID, page.Results)
	}
}
