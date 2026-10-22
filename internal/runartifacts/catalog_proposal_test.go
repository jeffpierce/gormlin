package runartifacts

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNestedReviewImagesProduceExactCurrentDiffAction(t *testing.T) {
	before := strings.Repeat("a", 64)
	after := strings.Repeat("b", 64)
	file := catalogProposalFile{Path: "src/shared.txt", Before: &catalogProposalImage{Exists: true, SHA256: before, Mode: "100644"}, After: &catalogProposalImage{Exists: true, SHA256: after, Mode: "100644"}}
	normalized := file.normalized()
	if normalized.BeforeSHA256 != before || normalized.AfterSHA256 != after || normalized.Disposition != "modified" {
		t.Fatalf("nested proposal image facts were not normalized: %+v", normalized)
	}
	repository := "C:/workspace/repo"
	observations := map[string]pathObservation{
		canonicalLocationID(repository, "workspace", file.Path) + "\x00" + file.Path: {Known: true, Exists: true, Digest: after, Changed: true},
	}
	if !proposalDiffMatches(observations, repository, file.Path, normalized.AfterSHA256, normalized.Disposition) {
		t.Fatal("exact retained after-image should expose the proposal diff action")
	}
	if proposalDiffMatches(observations, repository, file.Path, before, normalized.Disposition) {
		t.Fatal("a different retained image must not expose the proposal diff action")
	}
	if proposalDiffMatches(observations, "C:/workspace/other-repo", file.Path, after, normalized.Disposition) {
		t.Fatal("a same-path image from another repository must not expose the diff action")
	}
}

func TestAggregateDiffRequiresQualifiedRepositoryLocation(t *testing.T) {
	path := "src/shared.txt"
	repository := "C:/workspace/repo"
	location := canonicalLocationID(repository, "workspace", path)
	if !aggregateLocationMatches(repository, location, path) {
		t.Fatal("the retained aggregate location should qualify its repository member")
	}
	if aggregateLocationMatches("C:/workspace/other-repo", location, path) || aggregateLocationMatches(repository, "other-location", path) {
		t.Fatal("same-path or mismatched-location aggregate member must not qualify a diff")
	}
}

func TestPartialRunSetKeepsKnownCountsAndExactDiffAcrossOldReviews(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "catalog.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repoA, repoB := "C:/workspace/repo-a", "C:/workspace/repo-b"
	paths := []string{"src/other.txt", "src/shared.txt"}
	before, afterA, afterB := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("d", 64)
	filesA := proposalFiles(paths, before, afterA)
	filesB := proposalFiles(paths, before, afterB)
	proposalJSON := func(aggregate bool) string {
		p := catalogProposal{}
		if aggregate {
			p.RunSet = &catalogProposalRunSet{Digest: "old-run-set", Repositories: []catalogProposalRepository{
				proposalRepository(repoA, "old-snapshot-a", paths, filesA),
				proposalRepository(repoB, "old-snapshot-b", paths, filesB),
			}}
		} else {
			p.Snapshot = catalogProposalSnapshot{Repository: repoA, Digest: "worker-snapshot", Files: filesA}
		}
		raw, _ := json.Marshal(p)
		return string(raw)
	}
	write, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE review_proposals(proposal_id TEXT PRIMARY KEY,principal_id TEXT,run_id TEXT,snapshot_json TEXT,state TEXT,revision INTEGER,created_at TEXT)`,
		`CREATE TABLE review_actions(task_id TEXT,proposal_id TEXT,action TEXT,state TEXT,receipt_json TEXT,created_at TEXT)`,
	} {
		if _, err = write.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, old := range []struct{ id, at string }{{"old-worker", "2026-01-01T00:00:00Z"}, {"old-aggregate", "2026-01-02T00:00:00Z"}} {
		raw := proposalJSON(old.id == "old-aggregate")
		if _, err = write.Exec(ctx, `INSERT INTO review_proposals VALUES(?,?,?,?,?,?,?)`, old.id, "principal", "run", raw, "changes_requested", 2, old.at); err != nil {
			t.Fatal(err)
		}
	}
	current := catalogProposal{RunSet: &catalogProposalRunSet{Digest: "run-set-digest", Repositories: []catalogProposalRepository{
		proposalRepository(repoA, "snapshot-a", paths, filesA),
		proposalRepository(repoB, "snapshot-b", paths, filesB),
	}}}
	currentRaw, _ := json.Marshal(current)
	if _, err = write.Exec(ctx, `INSERT INTO review_proposals VALUES('partial','principal','run',?,'partially_landed',4,'2026-01-03T00:00:00Z')`, string(currentRaw)); err != nil {
		t.Fatal(err)
	}
	receipt := `{"schema_version":"gormlin.review.run-effects.v1","review_digest":"run-set-digest","repositories":[{"location_id":"` + canonicalLocationID(repoA, "workspace", paths[0]) + `","repository":"` + repoA + `","snapshot_digest":"snapshot-a","state":"completed","landing":{"commit":"e58e4b5197d77895d1b5961ba1caed6269c47fc6"}},{"location_id":"` + canonicalLocationID(repoB, "workspace", paths[0]) + `","repository":"` + repoB + `","snapshot_digest":"snapshot-b","state":"uncertain","candidates":[{"path":"src/other.txt","after_sha256":"` + afterB + `"},{"path":"src/shared.txt","after_sha256":"` + afterB + `"}]}]}`
	if _, err = write.Exec(ctx, `INSERT INTO review_actions VALUES('approved','partial','approve','completed',?,'2026-01-03T01:00:00Z')`, receipt); err != nil {
		t.Fatal(err)
	}
	if err = write.Commit(); err != nil {
		t.Fatal(err)
	}
	observations := map[string]pathObservation{}
	for _, path := range paths {
		observations[canonicalLocationID(repoA, "workspace", path)+"\x00"+path] = pathObservation{Known: true, Exists: true, Digest: strings.Repeat("c", 64)}
		observations[canonicalLocationID(repoB, "workspace", path)+"\x00"+path] = pathObservation{Known: true, Exists: true, Digest: afterB, Changed: true}
	}
	out := catalogSnapshot{Files: []seam.RunArtifactFile{
		{ArtifactID: "third-commit", Group: seam.RunArtifactCommitted},
		{ArtifactID: "outside", Group: seam.RunArtifactOutside},
		{ArtifactID: "evidence-a", Group: seam.RunArtifactEvidence},
		{ArtifactID: "evidence-b", Group: seam.RunArtifactEvidence},
	}, Issues: []seam.RunArtifactIssue{}}
	for _, path := range paths {
		location := canonicalLocationID(repoB, "workspace", path)
		out.Files = append(out.Files, seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, path), Group: seam.RunArtifactUncommitted, LocationID: location, Repository: repoB, Path: path, Sources: []seam.RunArtifactSourceRef{{SourceID: seam.OpaqueID("publication-" + path), SourceKind: "explicit_publication"}}})
	}
	read, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Rollback()
	store := &Store{ledger: db}
	if err = store.readReviewProposals(ctx, read, "run", "principal", observations, nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 8 || countGroup(out.Files, seam.RunArtifactUncommitted) != 2 || countGroup(out.Files, seam.RunArtifactCommitted) != 3 {
		t.Fatalf("known partial inventory should remain 8 files / 2 uncommitted: files=%d uncommitted=%d committed=%d", len(out.Files), countGroup(out.Files, seam.RunArtifactUncommitted), countGroup(out.Files, seam.RunArtifactCommitted))
	}
	var bDiffs int
	for _, file := range out.Files {
		if file.Group == seam.RunArtifactUncommitted && file.Action != nil && file.Action.Kind == "diff" && file.Action.ProposalID == "partial" && file.Action.Revision == 4 && file.Action.Digest == "run-set-digest" {
			if file.Repository != repoB || file.LocationID != canonicalLocationID(repoB, "workspace", file.Path) {
				t.Fatalf("same literal path resolved to the wrong repository: %+v", file)
			}
			bDiffs++
		}
	}
	if bDiffs != 2 {
		t.Fatalf("partial aggregate should expose exact current B diffs in repo B: got %d", bDiffs)
	}
	if len(out.Issues) != 0 || fileMembershipIncomplete(out.Issues, "publications", "review") || uncommittedMembershipIncomplete(out.Issues) {
		t.Fatalf("never-attempted old review created inventory uncertainty: %+v", out.Issues)
	}
}

func proposalFiles(paths []string, before, after string) []catalogProposalFile {
	files := make([]catalogProposalFile, 0, len(paths))
	for _, path := range paths {
		files = append(files, catalogProposalFile{Path: path, Disposition: "modified", BeforeSHA256: before, AfterSHA256: after})
	}
	return files
}

func proposalRepository(repository, snapshot string, paths []string, files []catalogProposalFile) catalogProposalRepository {
	entry := catalogProposalRepository{LocationID: canonicalLocationID(repository, "workspace", paths[0]), Snapshot: catalogProposalSnapshot{Repository: repository, Digest: snapshot, Files: files}, Files: []seam.RunReviewFileSource{}}
	for _, path := range paths {
		entry.Files = append(entry.Files, seam.RunReviewFileSource{Path: path})
	}
	return entry
}

func TestMembershipCountsRemainUnknownOnActualReadFailure(t *testing.T) {
	if !fileMembershipIncomplete([]seam.RunArtifactIssue{{Source: "review", Code: "source_read_failed"}}, "publications", "review") || !uncommittedMembershipIncomplete([]seam.RunArtifactIssue{{Source: "review", Code: "source_read_failed"}}) {
		t.Fatal("an actual review source read failure must keep affected membership counts unknown")
	}
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "membership.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	write, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE review_proposals(proposal_id TEXT PRIMARY KEY,principal_id TEXT,run_id TEXT,snapshot_json TEXT,state TEXT,revision INTEGER,created_at TEXT)`,
		`CREATE TABLE review_actions(task_id TEXT,proposal_id TEXT,action TEXT,state TEXT,receipt_json TEXT,created_at TEXT)`,
		`CREATE TABLE run_artifact_publications(publication_id TEXT PRIMARY KEY,principal_id TEXT,run_id TEXT,task_id TEXT,attempt_id TEXT)`,
		`CREATE TABLE run_artifact_file_versions(version_id TEXT,publication_id TEXT,location_id TEXT,location_intent TEXT,repository TEXT,path TEXT,commit_id TEXT,commit_scope_json TEXT,object_digest TEXT,created_at TEXT,ordinal INTEGER)`,
	} {
		if _, err = write.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	repository, path := "C:/workspace/repo", "src/missing-landing.txt"
	proposal := catalogProposal{Snapshot: catalogProposalSnapshot{Repository: repository, Digest: "snapshot", Files: []catalogProposalFile{{Path: path, Disposition: "modified", BeforeSHA256: strings.Repeat("a", 64), AfterSHA256: strings.Repeat("b", 64)}}}}
	raw, _ := json.Marshal(proposal)
	for _, item := range []struct{ id, state string }{{"landed-without-receipt", "landed"}, {"unobserved-current", "proposed"}} {
		if _, err = write.Exec(ctx, `INSERT INTO review_proposals VALUES(?,?,?,?,?,?,?)`, item.id, "principal", "run", string(raw), item.state, 1, "2026-01-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	if err = write.Commit(); err != nil {
		t.Fatal(err)
	}
	read, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Rollback()
	store := &Store{ledger: db}
	if _, err = read.Exec(ctx, `INSERT INTO run_artifact_publications VALUES('publication','principal','run','task','attempt')`); err != nil {
		t.Fatal(err)
	}
	if _, err = read.Exec(ctx, `INSERT INTO run_artifact_file_versions VALUES('version','publication','location','workspace',?,?, 'deadbeef','{}','`+strings.Repeat("b", 64)+`','2026-01-01T00:00:00Z',1)`, repository, "src/committed-without-scope.txt"); err != nil {
		t.Fatal(err)
	}
	publication := catalogSnapshot{Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	if err = store.readPublishedFiles(ctx, read, "snapshot", "run", "principal", nil, &publication); err != nil {
		t.Fatal(err)
	}
	if len(publication.Files) != 0 || !hasIssue(publication.Issues, "version", "commit_association_unobserved") || !fileMembershipIncomplete(publication.Issues, "publications") {
		t.Fatalf("unqualified published commit must be absent with unknown file membership: %+v", publication)
	}
	clean := map[string]pathObservation{canonicalLocationID(repository, "workspace", path) + "\x00" + path: {Known: true, Exists: true, Digest: strings.Repeat("c", 64)}}
	out := catalogSnapshot{Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	if err = store.readReviewProposals(ctx, read, "run", "principal", clean, nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 0 || !hasIssue(out.Issues, "landed-without-receipt", "landing_receipt_unavailable") || !fileMembershipIncomplete(out.Issues, "review") || !uncommittedMembershipIncomplete(out.Issues) {
		t.Fatalf("unqualified clean committed member must stay absent with unknown counts: %+v", out)
	}
	unobserved := catalogSnapshot{Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	if err = store.readReviewProposals(ctx, read, "run", "principal", map[string]pathObservation{}, nil, &unobserved); err != nil {
		t.Fatal(err)
	}
	if len(unobserved.Files) != 0 || !hasIssue(unobserved.Issues, "unobserved-current", "current_state_unobserved") || !fileMembershipIncomplete(unobserved.Issues, "review") || !uncommittedMembershipIncomplete(unobserved.Issues) {
		t.Fatalf("failed current-state observation must keep counts unknown: %+v", unobserved)
	}
}

func hasIssue(issues []seam.RunArtifactIssue, identity seam.OpaqueID, code string) bool {
	for _, issue := range issues {
		if issue.Identity == identity && issue.Code == code {
			return true
		}
	}
	return false
}

func TestProposalSourceFallbackKeepsOnlyItsQualifiedCoordinates(t *testing.T) {
	fallback := seam.RunArtifactSourceRef{SourceID: "proposal", SourceKind: "review_proposal", TaskID: "legacy-task", AttemptID: "legacy-attempt", Revision: 3}
	legacy := catalogProposalSources(nil, &fallback)
	if len(legacy) != 1 || legacy[0].TaskID != fallback.TaskID || legacy[0].AttemptID != fallback.AttemptID {
		t.Fatalf("known legacy proposal coordinates were dropped: %+v", legacy)
	}
	member := seam.RunReviewSourceReference{RunArtifactSourceRef: seam.RunArtifactSourceRef{SourceID: "member-source", SourceKind: "run_review_set", TaskID: "member-task", AttemptID: "member-attempt", Revision: 4, ObservedAt: time.Unix(10, 0).UTC()}}
	aggregate := catalogProposalSources([]seam.RunReviewSourceReference{member}, &fallback)
	if len(aggregate) != 1 || aggregate[0] != member.RunArtifactSourceRef {
		t.Fatalf("aggregate member provenance was replaced by legacy worker coordinates: %+v", aggregate)
	}
}
