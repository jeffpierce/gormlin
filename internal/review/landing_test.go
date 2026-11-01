package review

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLandingRetainsOnlyApprovedFilesAndUnrelatedIndex(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx, root := context.Background(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		value, err := gitText(ctx, root, args...)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--quiet")
	git("config", "user.name", "Fixture Agent")
	git("config", "user.email", "jeff+sandy@spectrumgamecreations.com")
	git("config", "core.autocrlf", "false")
	git("config", "core.filemode", "false")
	write("chosen.txt", "old\n")
	write("other.txt", "original\n")
	git("add", "--", "chosen.txt", "other.txt")
	git("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Isolated landing fixture")
	write("chosen.txt", "approved\n")
	write("other.txt", "unrelated staged\n")
	git("add", "--", "other.txt")
	staged := git("diff", "--cached", "--binary", "--", "other.txt")
	indexPath := git("rev-parse", "--path-format=absolute", "--git-path", "index")
	oldIndex, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := Capture(ctx, root, []string{"chosen.txt"})
	if err != nil {
		t.Fatal(err)
	}
	proposal := Proposal{ID: "isolated-approval", Intent: "Retain the approved change", Snapshot: snapshot}
	before := git("rev-parse", "HEAD")
	_, err = LandWithCoAuthors(ctx, proposal, nil, func(LandingReceipt) error { return errors.New("durable receipt unavailable") })
	if err == nil || git("rev-parse", "HEAD") != before {
		t.Fatal("landing advanced without the durable pre-effect receipt")
	}
	var retained LandingReceipt
	receipt, err := LandWithCoAuthors(ctx, proposal, nil, func(value LandingReceipt) error {
		if git("rev-parse", "HEAD") != before {
			t.Fatal("ref effect preceded receipt")
		}
		retained = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.IndexApplied || receipt.Commit != retained.Commit || git("rev-parse", "HEAD") != receipt.Commit {
		t.Fatal("missing exact landing receipt")
	}
	if git("diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD") != "chosen.txt" {
		t.Fatal("unrelated staged content entered commit")
	}
	if git("show", "HEAD:chosen.txt") != "approved" || git("show", "HEAD:other.txt") != "original" {
		t.Fatal("commit content differs from approval")
	}
	if git("diff", "--cached", "--binary", "--", "other.txt") != staged || git("diff", "HEAD", "--", "chosen.txt") != "" {
		t.Fatal("real index did not preserve unrelated staged work")
	}
	if strings.Contains(git("log", "-1", "--format=%B"), "Co-Authored-By:") {
		t.Fatal("landing invented a co-author identity without configured attribution")
	}
	// Simulate the actual interruption window: ref updated, original real
	// index still present. All mutation stays inside this isolated repository.
	if err := os.WriteFile(indexPath, oldIndex, 0600); err != nil {
		t.Fatal(err)
	}
	observation, err := ObserveLanding(ctx, proposal, retained)
	if err != nil || observation.State != "index_repair_available" {
		t.Fatalf("lost interrupted landing observation: %+v %v", observation, err)
	}
	git("update-ref", "refs/heads/another", before)
	git("symbolic-ref", "HEAD", "refs/heads/another")
	observation, err = ObserveLanding(ctx, proposal, retained)
	if err != nil || observation.State != "unresolved" {
		t.Fatalf("different branch was treated as safe to reapprove: %+v %v", observation, err)
	}
	git("symbolic-ref", "HEAD", retained.Ref)
	write("chosen.txt", "new staged work\n")
	git("add", "--", "chosen.txt")
	if observation, err := RepairLandingIndex(ctx, proposal, retained); err == nil || observation.State != "unresolved" {
		t.Fatal("index recovery overwrote a newer selected staged edit")
	}
	write("chosen.txt", "approved\n")
	if err := os.WriteFile(indexPath, oldIndex, 0600); err != nil {
		t.Fatal(err)
	}
	observation, err = RepairLandingIndex(ctx, proposal, retained)
	if err != nil || observation.State != "landed" {
		t.Fatalf("qualified index recovery failed: %+v %v", observation, err)
	}
	if git("diff", "--cached", "--binary", "--", "other.txt") != staged || git("diff", "HEAD", "--", "chosen.txt") != "" {
		t.Fatal("recovery changed unrelated staged work or approved files")
	}
	if _, err = LandWithCoAuthors(ctx, proposal, nil, func(LandingReceipt) error { return nil }); err == nil {
		t.Fatal("stale approved base was landed twice")
	}
}

func TestLandingMessageUsesOnlyConfiguredCoAuthorLines(t *testing.T) {
	proposal := Proposal{ID: "configured-attribution", Intent: "Land change", Snapshot: Snapshot{Digest: "sha256:fixture"}}
	configured := []string{
		"Co-Authored-By: Operator <operator@example.invalid>",
		"Co-Authored-By: Build Agent <build@example.invalid>",
	}
	message := landingMessage(proposal, configured)
	for _, line := range configured {
		if !strings.Contains(message, "\n"+line+"\n") {
			t.Fatalf("configured trailer was omitted: %q", line)
		}
	}
	if strings.Contains(landingMessage(proposal, nil), "Co-Authored-By:") {
		t.Fatal("empty configuration emitted a co-author trailer")
	}
}
