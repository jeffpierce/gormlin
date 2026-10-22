package palacememory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type identityService struct {
	readIDs   []int64
	mutations []seam.PalaceMemoryMutation
}

func (s *identityService) QueryMemories(context.Context, seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	return seam.PalaceMemoryPage{Database: "main", Memories: []seam.PalaceMemorySummary{{ID: 71, Subject: "fixture", MemoryType: "note"}}, Total: 1, Limit: 50}, nil
}

func (s *identityService) ReadMemory(_ context.Context, _ string, id int64) (seam.PalaceMemory, error) {
	s.readIDs = append(s.readIDs, id)
	version := "v1"
	if len(s.readIDs) > 1 {
		version = "v2"
	}
	return seam.PalaceMemory{ID: id, UpdatedAt: version, MemoryType: "note", Subject: "fixture", Content: "controlled fixture content"}, nil
}

func (s *identityService) MutateMemory(_ context.Context, mutation seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	s.mutations = append(s.mutations, mutation)
	memory := mutation.Memory
	memory.UpdatedAt = "v2"
	return seam.PalaceMemoryReceipt{CommandID: mutation.CommandID, Database: mutation.Database, Action: mutation.Action, Memory: memory, SavedAt: "fixture-time"}, nil
}

func TestPalaceMemoryOneIDFlowsSearchReadUpdateReadbackDelete(t *testing.T) {
	service := &identityService{}
	handler := Handler(service)

	search := callTool(t, handler, `{"action":"query","database":"main","text":"fixture"}`)
	var page struct {
		Memories []seam.PalaceMemorySummary `json:"memories"`
	}
	decodeJSONBlock(t, search, &page)
	if len(page.Memories) != 1 {
		t.Fatalf("search memories = %#v", page.Memories)
	}
	id := page.Memories[0].ID
	if id != 71 {
		t.Fatalf("fixture ID = %d", id)
	}

	callTool(t, handler, `{"action":"get","database":"main","memory_id":71,"expected_updated_at":"v1"}`)
	callTool(t, handler, `{"action":"save","database":"main","command_id":"update-1","memory_id":71,"expected_updated_at":"v1","memory":{"memory_type":"note","subject":"fixture revised","content":"controlled fixture content revised"}}`)
	callTool(t, handler, `{"action":"get","database":"main","memory_id":71,"expected_updated_at":"v2"}`)
	callTool(t, handler, `{"action":"delete","database":"main","command_id":"delete-1","memory_id":71,"expected_updated_at":"v2"}`)

	if len(service.readIDs) != 2 || service.readIDs[0] != id || service.readIDs[1] != id {
		t.Fatalf("read IDs = %v", service.readIDs)
	}
	if len(service.mutations) != 2 {
		t.Fatalf("mutations = %#v", service.mutations)
	}
	for i, mutation := range service.mutations {
		if mutation.Memory.ID != id {
			t.Fatalf("mutation %d ID = %d, want %d", i, mutation.Memory.ID, id)
		}
	}
}

func TestPalaceMemoryConflictingIDFormsAreRejected(t *testing.T) {
	_, err := Handler(&identityService{})(context.Background(), tools.ToolCall{Arguments: json.RawMessage(`{"action":"save","database":"main","command_id":"update-1","memory_id":71,"expected_updated_at":"v1","memory":{"id":72,"content":"x"}}`)})
	if err == nil || !strings.Contains(err.Error(), "memory_id conflicts with legacy memory.id") {
		t.Fatalf("conflicting ID error = %v", err)
	}

	var schema struct {
		Properties map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if _, advertised := schema.Properties["memory"].Properties["id"]; advertised {
		t.Fatal("advertised memory schema still exposes nested id")
	}
}
