package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMaintenanceAuditKeepsLegacyEdgeEvidenceInBoundedDiagnostic(t *testing.T) {
	const (
		privateLabel = "private-legacy-label"
		privateBody  = "private-memory-body"
		operation    = "audit-legacy-edges"
	)
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindToolFace, OperationID: operation})
	dir := t.TempDir()
	now := time.Now().UTC()
	snapshot := &snapshotData{
		Name: "main", NextID: 3,
		Memories: map[int64]*Memory{
			1: {ID: 1, Subject: "source", Content: privateBody, CreatedAt: now, UpdatedAt: now},
			2: {ID: 2, Subject: "target", CreatedAt: now, UpdatedAt: now},
		},
		OutEdges: make(map[int64][]*Edge), InEdges: make(map[int64][]*Edge),
	}
	for i := range maintenanceLegacySampleLimit + 2 {
		row := &Edge{SourceID: 1, TargetID: 2, RelationType: fmt.Sprintf("%s-%d", privateLabel, i),
			Class: EdgeClassUnclassified, CreatedAt: now, Strength: 1}
		snapshot.OutEdges[1] = append(snapshot.OutEdges[1], row)
		snapshot.InEdges[2] = append(snapshot.InEdges[2], row)
	}
	writeProbeGob(t, filepath.Join(dir, "main.gob"), snapshot)
	store, err := Open(ctx, dir, "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	var log bytes.Buffer
	service := NewMaintenanceService(store, nil, nil, slog.New(slog.NewJSONHandler(&log,
		&slog.HandlerOptions{Level: slog.LevelDebug})))
	audit, err := service.AuditPalace(ctx, seam.PalaceMaintenanceAuditQuery{Database: "main", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if audit.Edges != maintenanceLegacySampleLimit+2 || audit.Authority.Claims != 0 || !audit.Authority.ForkHeadsComplete {
		t.Fatalf("audit totals or authority changed: %+v", audit)
	}
	reply, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"unclassified_relation_total", "unclassified_relations", "unclassified_rows", "classified_on_read", privateLabel} {
		if bytes.Contains(reply, []byte(key)) {
			t.Errorf("audit exposes %q: %s", key, reply)
		}
	}

	var diagnostic struct {
		Message      string                    `json:"msg"`
		Operation    string                    `json:"operation_id"`
		Database     string                    `json:"db"`
		Sequence     uint64                    `json:"gen_seq"`
		Unclassified int                       `json:"unclassified_rows"`
		Ambiguous    int                       `json:"ambiguous_rows"`
		Samples      []maintenanceLegacySample `json:"ambiguous_samples"`
		Omitted      int                       `json:"ambiguous_samples_omitted"`
	}
	if err := json.Unmarshal(log.Bytes(), &diagnostic); err != nil {
		t.Fatalf("expected one diagnostic record: %v", err)
	}
	if diagnostic.Message != "palace maintenance audit" || diagnostic.Operation != operation ||
		diagnostic.Database != audit.Database || diagnostic.Sequence != audit.Generation.Sequence ||
		diagnostic.Unclassified != audit.Edges || diagnostic.Ambiguous != audit.Edges ||
		len(diagnostic.Samples) != maintenanceLegacySampleLimit || diagnostic.Omitted != 2 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}
	sample := diagnostic.Samples[0]
	if sample.SourceID != 1 || sample.TargetID != 2 || len(sample.RelationSHA256) != 64 ||
		sample.Reason != LegacyAmbiguousUnregisteredRelation ||
		strings.Contains(log.String(), privateLabel) || strings.Contains(log.String(), privateBody) {
		t.Fatalf("unexpected evidence or private text in diagnostic: %s", log.Bytes())
	}

	graph, err := store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "main", MemoryID: 1, Direction: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	if graph.Total != audit.Edges || len(graph.Edges) == 0 || graph.Edges[0].ClassValue != int(EdgeClassUnclassified) {
		t.Fatalf("audit affected stored graph: %+v", graph)
	}
}
