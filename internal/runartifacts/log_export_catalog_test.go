package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The artifact authority pages and opens real retained export records, even
// when many publications point at identical object bytes and old history is uncertain.
func TestLogExportCatalogPagesAndOpensRetainedLegacy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	objectsStore := objects.Store{Root: filepath.Join(root, "objects")}
	ref, err := objectsStore.Put(ctx, []byte("same immutable export"), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	objectPath, err := objectsStore.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	legacy := make([]seam.DAGLogExportReceipt, 50)
	for i := range legacy {
		legacy[i] = seam.DAGLogExportReceipt{RunID: "legacy-run", CommandID: seam.OpaqueID(fmt.Sprintf("cmd-%02d", i)),
			ReceiptID: seam.OpaqueID(fmt.Sprintf("receipt-%02d", i)), Digest: ref.Digest, Size: ref.Size,
			MediaType: ref.MediaType, Path: objectPath, CreatedAt: time.Now().UTC()}
	}
	body, err := json.Marshal(map[string]any{"run_id": "legacy-run", "principal": "p", "state": "completed", "created_at": time.Now().UTC().Format(time.RFC3339Nano), "log_exports": legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "legacy-run", Kind: "dag", State: jobfiles.StateDone, CreatedAt: time.Now().UTC(), Body: body}); err != nil {
		t.Fatal(err)
	}
	runs, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversation.NewStore(h, log), Configuration: config.NewAuthority(config.Config{}, log), Objects: &objectsStore, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	newReceipt, err := runs.ExportDAGLog(ctx, seam.DAGLogExportCommand{RunID: "legacy-run", CommandID: "new-export"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{sources: OwnedRunSources{Runs: runs}, objects: objectsStore, mem: newMemory(), log: log}
	snapshot := catalogSnapshot{RunID: "legacy-run", SnapshotID: "snapshot", Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	if err = s.readLogExports(ctx, "legacy-run", "p", &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Files) != 51 || len(snapshot.Issues) != 1 || snapshot.Issues[0].Code != "legacy_exports_unverified" {
		t.Fatalf("catalog files=%d issues=%+v", len(snapshot.Files), snapshot.Issues)
	}
	s.mem.putSnapshot("p", snapshot)
	endpoint := seam.SurfaceEndpoint{PrincipalID: "p"}
	first, err := s.QueryRunArtifacts(ctx, endpoint, seam.RunArtifactsQuery{RunID: "legacy-run", SnapshotID: "snapshot"})
	if err != nil || len(first.Files) != 50 || !first.HasMore {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := s.QueryRunArtifacts(ctx, endpoint, seam.RunArtifactsQuery{RunID: "legacy-run", SnapshotID: "snapshot", Cursor: first.NextCursor})
	if err != nil || len(second.Files) != 1 || second.HasMore || second.Files[0].VersionID != newReceipt.ReceiptID {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	for _, file := range []seam.RunArtifactFile{first.Files[0], second.Files[0]} {
		action := file.Action
		if action == nil {
			t.Fatal("retained export had no Open action")
		}
		command := seam.RunArtifactsOpenCommand{CommandID: seam.NewOpaqueID(), RunID: "legacy-run", SnapshotID: "snapshot", ArtifactID: file.ArtifactID,
			SourceID: action.SourceID, VersionID: action.VersionID, Action: "open"}
		receipt, opened, _, openErr := s.prepareOpen(ctx, endpoint, command, EditorConfig{})
		if openErr != nil || receipt.State != "launching" {
			t.Fatalf("prepare Open = %+v, %v", receipt, openErr)
		}
		if _, readErr := objectsStore.Read(ctx, opened); readErr != nil {
			t.Fatalf("retained object read: %v", readErr)
		}
	}
	if err = h.Jobs.WithSidecarPath("legacy-run", jobfiles.DAGLogExportsExt, func(path string) error {
		file, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if openErr != nil {
			return openErr
		}
		defer file.Close()
		_, writeErr := file.WriteString("{")
		return writeErr
	}); err != nil {
		t.Fatal(err)
	}
	partial := catalogSnapshot{Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	if err = s.readLogExports(ctx, "legacy-run", "p", &partial); err != nil {
		t.Fatal(err)
	}
	if len(partial.Files) != 51 || len(partial.Issues) != 1 || partial.Issues[0].Code != "log_export_tail_incomplete" || !fileMembershipIncomplete(partial.Issues, "dag_logs") {
		t.Fatalf("partial files=%d issues=%+v", len(partial.Files), partial.Issues)
	}
	if _, err = s.sourceObject(ctx, "p", "legacy-run", "snapshot", partial.Files[0].Action); err != nil {
		t.Fatalf("verified earlier export no longer opens: %v", err)
	}
}
