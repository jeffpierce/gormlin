package palacerecall

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestHandlerClampsRecallLimitAndContinues(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	store, err := palace.Open(ctx, filepath.Join(t.TempDir(), "store"), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := palace.NewRecallService(store, nil, nil, nil, log)
	result, err := Handler(service)(ctx, tools.ToolCall{Name: FamilyName,
		Arguments: []byte(`{"action":"single","database":"main","query":"x","limit":101}`)})
	if err != nil || result.IsError {
		t.Fatalf("recall handler rejected oversized limit: result=%+v err=%v", result, err)
	}
	var rendered struct {
		Page seam.PalaceRecallPage `json:"page"`
	}
	if err := json.Unmarshal([]byte(result.Content), &rendered); err != nil {
		t.Fatalf("decode rendered recall: %v; result=%s", err, result.Content)
	}
	if rendered.Page.LimitAdjustment == nil || rendered.Page.LimitAdjustment.Requested != 101 || rendered.Page.LimitAdjustment.Applied != 100 {
		t.Fatalf("rendered recall omitted its limit adjustment: %+v", rendered.Page)
	}
	if !strings.Contains(logs.String(), "requested_limit=101") || !strings.Contains(logs.String(), "applied_limit=100") ||
		!strings.Contains(logs.String(), "cause=recall_limit_out_of_range") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("recall clamp is absent from the route log: %s", logs.String())
	}
}
