package palacesimilarity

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

func TestHandlerClampsSimilarityLimitAndContinues(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	store, err := palace.Open(ctx, filepath.Join(t.TempDir(), "store"), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cohort := func(context.Context) (palace.VectorCohort, error) {
		return palace.VectorCohort{Model: "test", InputScheme: "subject+content", Dimensions: 2}, nil
	}
	projection := palace.NewSimilarityProjection(store, nil, cohort, log)
	service := palace.NewSimilarityService(store, projection)
	result, err := Handler(service)(ctx, tools.ToolCall{Name: FamilyName,
		Arguments: []byte(`{"action":"neighbors","database":"main","memory_id":1,"limit":101}`)})
	if err != nil || result.IsError {
		t.Fatalf("similarity handler rejected oversized limit: result=%+v err=%v", result, err)
	}
	var rendered struct {
		Neighbors seam.PalaceSimilarityNeighborsReply `json:"neighbors"`
	}
	if err := json.Unmarshal([]byte(result.Content), &rendered); err != nil {
		t.Fatalf("decode rendered neighbors: %v; result=%s", err, result.Content)
	}
	if rendered.Neighbors.LimitAdjustment == nil || rendered.Neighbors.LimitAdjustment.Requested != 101 || rendered.Neighbors.LimitAdjustment.Applied != 100 {
		t.Fatalf("rendered neighbors omitted its limit adjustment: %+v", rendered.Neighbors)
	}
	if !strings.Contains(logs.String(), "requested_limit=101") || !strings.Contains(logs.String(), "applied_limit=100") ||
		!strings.Contains(logs.String(), "cause=projection_limit_invalid") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("similarity clamp is absent from the route log: %s", logs.String())
	}
}
