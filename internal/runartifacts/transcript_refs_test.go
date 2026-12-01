package runartifacts

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSources struct {
	truthSources
	state    string
	revision int64 // 0 reads as 1
}

func (s *stateSources) ReadRun(context.Context, seam.OpaqueID) (RunInfo, error) {
	return RunInfo{Principal: "p", Revision: max(s.revision, 1), State: s.state}, nil
}

// movingTranscripts is a conversation that grows on every read, like a run's worker mid-turn.
type movingTranscripts struct{ reads, heads int }

func (m *movingTranscripts) ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	m.heads++
	return []seam.RunTranscriptTarget{{RunID: "r", ConversationID: "conv0001", StandingAgentID: "a", HeadID: seam.OpaqueID("head" + string(rune('a'+m.heads))), Generation: 1}}, nil
}
func (*movingTranscripts) ValidateRunTranscriptTarget(context.Context, seam.RunTranscriptTarget) error {
	return nil
}
func (m *movingTranscripts) ArtifactTranscript(_ context.Context, c seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error) {
	m.reads++
	return c, 195 << 20, nil
}
func (m *movingTranscripts) ReadArtifactTranscript(_ context.Context, id seam.OpaqueID, offset int64) ([]byte, bool, error) {
	return []byte("one bounded page"), offset == 0, nil
}

func countFiles(t *testing.T, dir string) (n int) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func stateStore(t *testing.T, state string) (*Store, *stateSources, *movingTranscripts) {
	s := truthStore(t)
	src := &stateSources{state: state}
	reader := &movingTranscripts{}
	s.sources, s.transcripts, s.transcriptTargets = src, reader, reader
	return s, src, reader
}

// A run that has not ended is refreshed on every sweep. It must hold one reference and write nothing.
func TestLiveRunTranscriptIsReferencedNotCopied(t *testing.T) {
	s, _, reader := stateStore(t, "running")
	for i := 0; i < 6; i++ {
		if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
			t.Fatal(err)
		}
	}
	if n := countFiles(t, filepath.Dir(s.objects.Root)); n != 0 {
		t.Fatalf("a live run wrote %d files", n)
	}
	if reader.reads != 6 {
		t.Fatalf("got %d metadata reads, want one per capture", reader.reads)
	}
	got := truthQuery(t, s)
	if len(got.Files) != 1 || got.Files[0].ReferenceCoordinate == nil {
		t.Fatalf("catalog: %+v", got.Files)
	}
}

func TestEndedRunTranscriptFreezesReferenceInPlace(t *testing.T) {
	s, src, _ := stateStore(t, "running")
	ctx := context.Background()
	if err := s.CaptureRunTranscripts(ctx, "r"); err != nil {
		t.Fatal(err)
	}
	live := truthQuery(t, s)
	src.state = "completed"
	if err := s.CaptureRunTranscripts(ctx, "r"); err != nil {
		t.Fatal(err)
	}
	ended := truthQuery(t, s)
	if len(ended.Files) != 1 || ended.Files[0].Action.SourceID != live.Files[0].Action.SourceID {
		t.Fatalf("source changed: live %+v ended %+v", live.Files, ended.Files)
	}
	frozen := *ended.Files[0].ReferenceCoordinate
	if frozen.HeadID == live.Files[0].ReferenceCoordinate.HeadID {
		t.Fatal("end did not advance coordinate")
	}
	if err := s.CaptureRunTranscripts(ctx, "r"); err != nil {
		t.Fatal(err)
	}
	if got := *truthQuery(t, s).Files[0].ReferenceCoordinate; got != frozen {
		t.Fatalf("coordinate moved after finish: %+v", got)
	}
	if n := countFiles(t, s.objects.Root); n != 0 {
		t.Fatalf("stored %d objects", n)
	}
}

func TestOpeningALiveTranscriptReadsOnePageWithoutCopy(t *testing.T) {
	s, _, _ := stateStore(t, "running")
	if err := s.CaptureRunTranscripts(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	got := truthQuery(t, s)
	file := got.Files[0]
	receipt, err := s.OpenRunArtifact(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, evidenceOpenCommand(got, file))
	if err != nil || receipt.State != "loaded" || receipt.TranscriptPage == nil || !receipt.TranscriptPage.HasMore {
		t.Fatalf("open: %+v %v", receipt, err)
	}
	if n := countFiles(t, filepath.Dir(s.objects.Root)); n != 0 {
		t.Fatalf("open wrote %d files", n)
	}
}

func writeCopy(t *testing.T, s *Store, run, conv, head string, gen int, age time.Duration, extra string) string {
	t.Helper()
	body := []byte(`{"schema":"gormlin.run_artifacts.transcript.v1","target":{"run_id":"` + run + `","conversation_id":"` + conv + `","standing_agent_id":"a"},"head_id":"` + head + `","generation":` + itoaTest(gen) + `,"transcript":{"x":"` + extra + `"}}`)
	ref, err := s.objects.Put(context.Background(), body, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	_, path, _ := retainedViewPath(filepath.Dir(s.objects.Root), ref.Digest, transcriptName(seam.OpaqueID(conv), gen, seam.OpaqueID(head)))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o444); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return ref.Digest
}

func itoaTest(n int) string { return string(rune('0' + n)) }

func TestPruneKeepsNewestPerEndedRunAndNeverTouchesLiveRuns(t *testing.T) {
	s, src, _ := stateStore(t, "completed")
	oldA := writeCopy(t, s, "done", "conv0001", "h1", 1, 5*time.Hour, "a")
	midA := writeCopy(t, s, "done", "conv0001", "h2", 2, 4*time.Hour, "bb")
	newA := writeCopy(t, s, "done", "conv0001", "h3", 3, 3*time.Hour, "ccc")
	otherConv := writeCopy(t, s, "done", "conv0002", "h1", 1, 5*time.Hour, "d")
	recent := writeCopy(t, s, "done", "conv0001", "h4", 4, time.Minute, "eeee")
	report, err := s.PruneTranscriptSnapshots(context.Background(), time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	present := func(d string) bool { _, err := os.Stat(mustPath(t, s, d)); return err == nil }
	// recent is the newest; older copies are superseded; the kept ones lose only their readable duplicate.
	if present(oldA) || present(midA) || present(newA) {
		t.Fatalf("superseded copies' objects remain: %+v", report)
	}
	if !present(recent) || !present(otherConv) {
		t.Fatalf("kept copies' objects were removed: %+v", report)
	}
	if report.FilesRemoved != 3 || report.ObjectsRemoved != 3 || report.KeptNewest != 2 || report.ViewsDeduped != 1 {
		t.Fatalf("report: %+v", report)
	}
	if n := countFiles(t, retainedRoot(s.objects.Root)); n != 1 { // only the recent view: too new to touch
		t.Fatalf("%d views remain, want 1", n)
	}
	// A run that has not ended keeps everything.
	src.state = "running"
	live1 := writeCopy(t, s, "live", "conv0003", "h1", 1, 5*time.Hour, "x")
	live2 := writeCopy(t, s, "live", "conv0003", "h2", 2, 4*time.Hour, "yy")
	report, err = s.PruneTranscriptSnapshots(context.Background(), time.Hour, 0)
	if err != nil || report.FilesRemoved != 0 || report.KeptReferenced < 2 || !present(live1) || !present(live2) {
		t.Fatalf("live run was pruned: %+v %v", report, err)
	}
}

func TestPrunePreservesObjectReferencedByArtifactManifest(t *testing.T) {
	s, _, _ := stateStore(t, "completed")
	artifactDigest := writeCopy(t, s, "done", "conv0001", "h1", 1, 5*time.Hour, "shared")
	writeCopy(t, s, "done", "conv0001", "h2", 2, 3*time.Hour, "newer")
	manifestRoot := filepath.Join(filepath.Dir(s.objects.Root), "artifact-records")
	if err := os.MkdirAll(manifestRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"id":"%s","versions":[{"version":1,"digest":"%s"}]}`, strings.Repeat("a", 32), artifactDigest)
	if err := os.WriteFile(filepath.Join(manifestRoot, strings.Repeat("a", 32)+".json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	s.SetArtifactManifestRoot(manifestRoot)
	report, err := s.PruneTranscriptSnapshots(context.Background(), time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mustPath(t, s, artifactDigest)); err != nil {
		t.Fatalf("manifest-referenced object was pruned: %+v %v", report, err)
	}
	if report.ObjectsRemoved != 0 {
		t.Fatalf("prune removed a referenced object: %+v", report)
	}
}

func mustPath(t *testing.T, s *Store, digest string) string {
	p, err := s.objects.PathForDigest(digest)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
