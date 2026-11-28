package palace

// recall_degraded_correlation_test.go — on c3ff82f the direct-recall
// degradation and recovery records named no call: no op, no database, no
// trace. At the default floor the warning can be the only record written, so
// it must say which call degraded, and join to that call's recall unit.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type switchRecallEmbedder struct{ broken *bool }

func (e switchRecallEmbedder) EmbedRecallQuery(context.Context, string) ([]float32, seam.PalaceEmbeddingProfile, error) {
	vector := []float32{1, 0}
	if *e.broken {
		vector = []float32{0, 0}
	}
	return vector, seam.PalaceEmbeddingProfile{Model: "test-model", InputScheme: "text", ModelDigest: "digest-1", Dimensions: 2}, nil
}

func TestRecallDegradationRecordsNameTheirCall(t *testing.T) {
	denyDenseFixtureNetwork(t)
	store, ctx := recallTestStore(t)
	var buf bytes.Buffer
	broken := true
	service := NewRecallService(store, switchRecallEmbedder{&broken}, nil, nil,
		slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	options := seam.RecallOptions{Query: "rendering pipeline", Limit: 10}
	recall := func(many bool) {
		t.Helper()
		var err error
		if many {
			_, err = service.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main"}, RecallOptions: options})
		} else {
			_, err = service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: options})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	recall(false) // degrades
	broken = false
	recall(false) // recovers
	broken = true
	recall(true) // degrades again, many-database call

	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("record %q: %v", line, err)
		}
		records = append(records, record)
	}
	units := map[string]map[string]any{} // unit_id → the recall unit's fields, and its trace
	for _, r := range records {
		if r["msg"] == "unit.end" && r["unit_kind"] == recallUnitKind {
			fields, _ := r["fields"].(map[string]any)
			fields["trace_id"] = r["trace_id"]
			units[r["unit_id"].(string)] = fields
		}
	}
	var seen []string
	for _, r := range records {
		msg, _ := r["msg"].(string)
		if (msg != "recall_degraded" && msg != "recall_recovered") || r["level"] == "DEBUG" {
			continue // the page's DEBUG detail line shares the name and is per-call already
		}
		unitID, _ := r["unit_id"].(string)
		unit, ok := units[unitID]
		if !ok || r["trace_id"] != unit["trace_id"] || r["trace_id"] == "" {
			t.Fatalf("%s does not join to its recall unit: %v", msg, r)
		}
		if op, _ := r["op"].(string); op == "" || op != unit["recall_op"] {
			t.Fatalf("%s op = %v, its unit's recall_op = %v", msg, r["op"], unit["recall_op"])
		}
		database, _ := r["db"].(string)
		if unit["call"] == "single" && database != "main" {
			t.Fatalf("%s from a single-database call names db %q", msg, database)
		}
		if unit["call"] == "many" && (database != "" || !strings.Contains(stringify(r["databases"]), "main")) {
			t.Fatalf("%s from a many-database call: db %q databases %v", msg, database, r["databases"])
		}
		seen = append(seen, msg+"/"+unit["call"].(string))
	}
	if strings.Join(seen, ",") != "recall_degraded/single,recall_recovered/single,recall_degraded/many" {
		t.Fatalf("transition records = %v", seen)
	}
	t.Logf("transition records, each joined to its recall unit: %v", seen)
}

func stringify(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
