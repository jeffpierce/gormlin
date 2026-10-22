package palacememory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type memoryServiceStub struct {
	memory  seam.PalaceMemory
	receipt seam.PalaceMemoryReceipt
}

func (s memoryServiceStub) QueryMemories(context.Context, seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	return seam.PalaceMemoryPage{}, nil
}

func (s memoryServiceStub) ReadMemory(context.Context, string, int64) (seam.PalaceMemory, error) {
	return s.memory, nil
}

func (s memoryServiceStub) MutateMemory(context.Context, seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	return s.receipt, nil
}

func TestPalaceMemoryGetUTF8RangesAndVersionPin(t *testing.T) {
	content := "a😀éz"
	service := memoryServiceStub{memory: seam.PalaceMemory{ID: 7, UpdatedAt: "v1", MemoryType: "note", Subject: "range", Content: content}}
	handler := Handler(service)

	first := callTool(t, handler, `{"action":"get","database":"main","memory_id":7,"max_bytes":5,"expected_updated_at":"v1"}`)
	var firstResult struct {
		Memory       seam.PalaceMemory `json:"memory"`
		ContentRange contentRange      `json:"content_range"`
	}
	decodeJSONBlock(t, first, &firstResult)
	if firstResult.Memory.Content != "a😀" || firstResult.ContentRange.ReturnedBytes != 5 || firstResult.ContentRange.Complete || firstResult.ContentRange.EOF || firstResult.ContentRange.NextOffsetBytes != 5 {
		t.Fatalf("first range = %+v / %q", firstResult.ContentRange, firstResult.Memory.Content)
	}

	last := callTool(t, handler, `{"action":"get","database":"main","memory_id":7,"offset_bytes":5,"max_bytes":5,"expected_updated_at":"v1"}`)
	var lastResult struct {
		Memory       seam.PalaceMemory `json:"memory"`
		ContentRange contentRange      `json:"content_range"`
	}
	decodeJSONBlock(t, last, &lastResult)
	if lastResult.Memory.Content != "éz" || lastResult.ContentRange.Complete || !lastResult.ContentRange.EOF || lastResult.ContentRange.NextOffsetBytes != len([]byte(content)) {
		t.Fatalf("last range = %+v / %q", lastResult.ContentRange, lastResult.Memory.Content)
	}

	if _, err := handler(context.Background(), tools.ToolCall{Arguments: json.RawMessage(`{"action":"get","database":"main","memory_id":7,"offset_bytes":1,"max_bytes":1}`)}); err == nil {
		t.Fatal("range ending inside a UTF-8 rune was accepted")
	}
	if _, err := handler(context.Background(), tools.ToolCall{Arguments: json.RawMessage(`{"action":"get","database":"main","memory_id":7,"offset_bytes":2,"max_bytes":5}`)}); err == nil {
		t.Fatal("non-boundary offset was accepted")
	}
	if _, err := handler(context.Background(), tools.ToolCall{Arguments: json.RawMessage(`{"action":"get","database":"main","memory_id":7,"expected_updated_at":"old"}`)}); err == nil || !strings.Contains(err.Error(), string(seam.CodeGenerationStale)) {
		t.Fatalf("stale range error = %v", err)
	}

	full := callTool(t, handler, `{"action":"get","database":"main","memory_id":7,"expected_updated_at":"v1"}`)
	var fullResult struct {
		ContentRange contentRange `json:"content_range"`
	}
	decodeJSONBlock(t, full, &fullResult)
	if !fullResult.ContentRange.Complete || !fullResult.ContentRange.EOF {
		t.Fatalf("full range = %+v", fullResult.ContentRange)
	}
}

func TestPalaceMemoryMutationProjectionOmitsContent(t *testing.T) {
	content := strings.Repeat("x", 1024)
	sum := sha256.Sum256([]byte(content))
	service := memoryServiceStub{receipt: seam.PalaceMemoryReceipt{CommandID: "save-1", Database: "main", Action: "save", SavedAt: "now", Memory: seam.PalaceMemory{
		ID: 9, UpdatedAt: "v2", MemoryType: "note", Subject: "large", Content: content, Foundational: true,
		WrittenBy: &seam.WrittenBy{Label: "face codex", WriterStamp: seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: "face:codex", OperationID: "op-memory"}},
	}, WrittenBy: &seam.WrittenBy{Label: "face codex", WriterStamp: seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: "face:codex", OperationID: "op-memory"}}}}
	result := callTool(t, Handler(service), `{"action":"save","database":"main","command_id":"save-1","memory":{"id":0,"memory_type":"note","subject":"large","content":"x"}}`)
	var wire struct {
		Receipt struct {
			Memory    map[string]any `json:"memory"`
			WrittenBy seam.WrittenBy `json:"written_by"`
		} `json:"receipt"`
	}
	decodeJSONBlock(t, result, &wire)
	memory := wire.Receipt.Memory
	if memory["content"] != nil || memory["content_omitted"] != true || memory["content_bytes"] != float64(len([]byte(content))) || memory["content_sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("mutation projection = %#v", memory)
	}
	var memoryWriter seam.WrittenBy
	rawWriter, _ := json.Marshal(memory["written_by"])
	if err := json.Unmarshal(rawWriter, &memoryWriter); err != nil || memoryWriter.Principal != "face:codex" || memoryWriter.OperationID != "op-memory" || wire.Receipt.WrittenBy.Principal != "face:codex" {
		t.Fatalf("mutation writer projections = memory:%+v receipt:%+v err:%v", memoryWriter, wire.Receipt.WrittenBy, err)
	}
}

func TestPalaceMemoryMisplacedExpectedUpdatedAtExplainsPlacement(t *testing.T) {
	_, err := Handler(memoryServiceStub{})(context.Background(), tools.ToolCall{Arguments: json.RawMessage(`{"action":"save","database":"main","command_id":"save-1","memory":{"id":7,"expected_updated_at":"v1","content":"updated"}}`)})
	if err == nil || !strings.Contains(err.Error(), "expected_updated_at belongs at the request level, beside memory") {
		t.Fatalf("misplaced version error = %v", err)
	}
}

func TestPalaceMemoryInvalidArgumentsNameTheField(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"unknown nested field", `{"action":"save","database":"main","command_id":"save-1","memory":{"content":"x","mystery":"y"}}`, `unknown Palace memory field "mystery"`},
		{"wrong field type", `{"action":"query","database":"main","limit":"many"}`, `Palace memory field "limit" expects int, received string`},
		{"malformed JSON", `{"action":"query","database":"main",}`, `malformed Palace memory JSON at byte`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Handler(memoryServiceStub{})(context.Background(), tools.ToolCall{Arguments: json.RawMessage(tc.raw)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func callTool(t *testing.T, handler tools.RichHandler, raw string) tools.ToolResult {
	t.Helper()
	result, err := handler(context.Background(), tools.ToolCall{Arguments: json.RawMessage(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func decodeJSONBlock(t *testing.T, result tools.ToolResult, target any) {
	t.Helper()
	if len(result.Blocks) != 1 || result.Blocks[0].Type != tools.BlockTypeJSON {
		t.Fatalf("blocks = %#v", result.Blocks)
	}
	if err := json.Unmarshal(result.Blocks[0].Data, target); err != nil {
		t.Fatal(err)
	}
}
