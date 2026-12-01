package runartifacts

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Opening from a snapshot the catalog no longer holds answers from the run's
// current catalog (decision=snapshot_moved) instead of refusing; a file the
// current catalog does not have is refused in plain words.
func TestOpenFromEvictedSnapshotUsesCurrentCatalog(t *testing.T) {
	s := truthStore(t)
	reader := &truthTranscripts{}
	s.transcripts, s.transcriptTargets = reader, reader
	if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	file := truthQuery(t, s).Files[0]
	command := seam.RunArtifactsOpenCommand{CommandID: "open", RunID: "r", SnapshotID: "evicted", ArtifactID: file.ArtifactID, SourceID: file.Action.SourceID, VersionID: file.Action.VersionID, Action: "open"}
	// A found reference opens its bounded preview without an editor.
	receipt, err := s.OpenRunArtifact(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, command)
	if err != nil || receipt.State != "loaded" || receipt.TranscriptPage == nil {
		t.Fatalf("open from evicted snapshot: %+v %v", receipt, err)
	}
	command.CommandID, command.ArtifactID = "gone", "no-such-file"
	_, err = s.OpenRunArtifact(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, command)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "artifact_gone" {
		t.Fatalf("missing file: %v", err)
	}
}
