package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type truthSources struct {
	unavailableSources
	publicationErr, reviewErr error
}

func (s *truthSources) ReadRun(context.Context, seam.OpaqueID) (RunInfo, error) {
	return RunInfo{Principal: "p", Revision: 1}, nil
}
func (s *truthSources) Publications(context.Context, seam.OpaqueID) ([]json.RawMessage, error) {
	return nil, s.publicationErr
}
func (s *truthSources) ReviewProposals(context.Context, string, seam.OpaqueID) ([]ProposalRow, error) {
	return nil, s.reviewErr
}
func (s *truthSources) LogExports(context.Context, string, seam.OpaqueID) ([]LogExportRow, error) {
	return nil, nil
}

type truthJobs struct{ CommandJobs }

func (truthJobs) JobsForRun(context.Context, seam.OpaqueID) ([]seam.JobRecord, error) {
	return nil, nil
}

type truthTranscripts struct{ missing bool }

func (s *truthTranscripts) ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	return []seam.RunTranscriptTarget{{RunID: "r", ConversationID: "first", StandingAgentID: "a"}, {RunID: "r", ConversationID: "later", StandingAgentID: "a"}}, nil
}
func (*truthTranscripts) ValidateRunTranscriptTarget(context.Context, seam.RunTranscriptTarget) error {
	return nil
}
func (s *truthTranscripts) ArtifactTranscript(_ context.Context, c seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error) {
	if c.ConversationID == "first" && s.missing {
		return c, 0, os.ErrNotExist
	}
	c.HeadID, c.Generation = "head", 1
	return c, 100, nil
}
func (s *truthTranscripts) ReadArtifactTranscript(_ context.Context, id seam.OpaqueID, _ int64) ([]byte, bool, error) {
	if id == "first" && s.missing {
		return nil, false, os.ErrNotExist
	}
	return []byte("original transcript"), false, nil
}
func truthStore(t *testing.T) *Store {
	t.Helper()
	return &Store{mem: newMemory(), sources: &truthSources{}, jobs: truthJobs{}, objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}
func truthQuery(t *testing.T, s *Store) seam.RunArtifactsReply {
	t.Helper()
	got, err := s.QueryRunArtifacts(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, seam.RunArtifactsQuery{RunID: "r"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCatalogTruthTranscriptPartialRecovery(t *testing.T) {
	s := truthStore(t)
	reader := &truthTranscripts{missing: true}
	s.transcripts = reader
	s.transcriptTargets = reader
	if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
		t.Fatalf("capture: %v", err)
	}
	got := truthQuery(t, s)
	if len(got.Files) != 2 || got.FileCount == nil || got.ResourceCount == nil || len(got.Issues) != 0 || !anyDeleted(got.Files) {
		t.Fatalf("partial: %+v", got)
	}
	reader.missing = false
	if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	got = truthQuery(t, s)
	if len(got.Files) != 2 || got.FileCount == nil || *got.FileCount != 2 || len(got.Issues) != 0 {
		t.Fatalf("recovered: %+v", got)
	}
}

func TestCatalogTruthIndependentSourcesAndOpenFailure(t *testing.T) {
	s := truthStore(t)
	reader := &truthTranscripts{}
	s.transcripts = reader
	s.transcriptTargets = reader
	if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	sources := s.sources.(*truthSources)
	sources.publicationErr = errors.New("publication unreadable")
	sources.reviewErr = errors.New("review unreadable")
	got := truthQuery(t, s)
	if len(got.Files) != 2 || got.FileCount != nil || got.UncommittedCount != nil || got.SourceSetID != "" {
		t.Fatalf("partial sources: %+v", got)
	}
	file := got.Files[0]
	// The preview does not need an editor and stays out of action history.
	receipt, err := s.OpenRunArtifact(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, seam.RunArtifactsOpenCommand{CommandID: "open", RunID: "r", SnapshotID: got.SnapshotID, ArtifactID: file.ArtifactID, SourceID: file.Action.SourceID, VersionID: file.Action.VersionID, Action: "open"})
	if err != nil || receipt.State != "loaded" || receipt.TranscriptPage == nil || receipt.TranscriptPage.Text != "original transcript" {
		t.Fatalf("open failure: %+v %v", receipt, err)
	}
	refreshed := truthQuery(t, s)
	if len(refreshed.OpenReceipts) != 0 {
		t.Fatalf("lost failed receipt: %+v", refreshed.OpenReceipts)
	}
	sources.publicationErr = nil
	sources.reviewErr = nil
	if got = truthQuery(t, s); got.FileCount == nil || len(got.Issues) != 0 {
		t.Fatalf("sources did not recover: %+v", got)
	}
}

type heldDiff struct{ entered, release chan struct{} }

func (h heldDiff) Query(context.Context, seam.SurfaceEndpoint, seam.ReviewQuery) (seam.ReviewReply, error) {
	close(h.entered)
	<-h.release
	return seam.ReviewReply{}, artifactError("review_diff_missing", "The change for this file could not be loaded.")
}
func TestCatalogTruthLiveDiffRefresh(t *testing.T) {
	s := truthStore(t)
	s.setTranscriptIssues("r", nil)
	h := heldDiff{make(chan struct{}), make(chan struct{})}
	s.review = h
	snapshot := catalogSnapshot{RunID: "r", SnapshotID: "snap", Files: []seam.RunArtifactFile{{ArtifactID: "file", Path: "file.go", Action: &seam.RunArtifactAction{Kind: "diff", SourceID: "source", ProposalID: "proposal", Revision: 1, Digest: "digest", Path: "file.go"}}}}
	s.mem.putSnapshot("p", snapshot)
	done := make(chan seam.RunArtifactsOpenReceipt, 1)
	go func() {
		r, _ := s.OpenRunArtifact(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, seam.RunArtifactsOpenCommand{CommandID: "diff", RunID: "r", SnapshotID: "snap", ArtifactID: "file", SourceID: "source", Action: "diff"})
		done <- r
	}()
	<-h.entered
	got := truthQuery(t, s)
	close(h.release)
	receipt := <-done
	if len(got.OpenReceipts) != 1 || got.OpenReceipts[0].State != "launching" {
		t.Fatalf("live receipt: %+v", got.OpenReceipts)
	}
	if receipt.State != "failed" || receipt.ErrorCode != "review_diff_missing" || receipt.ErrorRemedy == "" {
		t.Fatalf("diff failure: %+v", receipt)
	}
	if after := truthQuery(t, s); after.OpenReceipts[0].State != "failed" {
		t.Fatalf("completion: %+v", after.OpenReceipts)
	}
}

func anyDeleted(files []seam.RunArtifactFile) bool {
	for _, file := range files {
		if file.State == seam.RunArtifactStateDeleted {
			return true
		}
	}
	return false
}
