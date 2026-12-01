package palacesemantic

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type provenanceSemanticService struct{}

func (provenanceSemanticService) EmbedMemory(_ context.Context, in seam.PalaceEmbedRequest) (seam.PalaceEmbedReceipt, error) {
	return seam.PalaceEmbedReceipt{CommandID: in.CommandID, Database: in.Database, MemoryID: in.MemoryID, InputSHA256: "digest", InputBytes: 4, SavedAt: "now"}, nil
}

func (provenanceSemanticService) SearchMemories(_ context.Context, in seam.PalaceSemanticQuery) (seam.PalaceSemanticPage, error) {
	return seam.PalaceSemanticPage{Database: in.Database, Hits: []seam.PalaceSemanticHit{{Memory: seam.PalaceMemorySummary{ID: 9, Subject: "match"}}}, Eligible: 2, Indexed: 1, Missing: 1, ObservedAt: "now"}, nil
}

func TestSemanticHandlerKeepsProvenanceInLogs(t *testing.T) {
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation"})
	handler := Handler(provenanceSemanticService{})
	for _, args := range []string{
		`{"action":"embed","database":"notes","memory_id":9,"command_id":"cmd"}`,
		`{"action":"search","database":"notes","text":"match"}`,
	} {
		result, err := handler(ctx, tools.ToolCall{Name: FamilyName, Arguments: []byte(args)})
		if err != nil || result.IsError {
			t.Fatalf("semantic route %s: %+v %v", args, result, err)
		}
		for _, field := range []string{`"receipt"`, `"observed_at"`} {
			if strings.Contains(result.Content, field) {
				t.Errorf("agent result includes host provenance %s: %s", field, result.Content)
			}
		}
	}
	for _, field := range []string{`"command_id":"cmd"`, `"input_sha256":"digest"`, `"observed_at":"now"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("host log lost %s: %s", field, logs.String())
		}
	}
}
