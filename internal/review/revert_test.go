package review

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInverseCommitPreservesOtherWorkAndRecoversFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx, root := context.Background(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := gitText(ctx, root, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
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
	write("modified.txt", "before\n")
	write("deleted.txt", "restore this\n")
	write("binary.bin", "\x00before\x01")
	write("other.txt", "initial\n")
	git("add", "--", "modified.txt", "deleted.txt", "binary.bin", "other.txt")
	git("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Isolated revert fixture\n\nCo-Authored-By: Fixture Agent <fixture@example.invalid>")
	write("modified.txt", "approved\n")
	write("added.txt", "remove this\n")
	write("binary.bin", "\x00after\x02")
	if err := os.Remove(filepath.Join(root, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Capture(ctx, root, []string{"modified.txt", "added.txt", "deleted.txt", "binary.bin"})
	if err != nil {
		t.Fatal(err)
	}
	proposal := Proposal{ID: "inverse-fixture", Intent: "Exact change", Snapshot: snapshot}
	landed, err := LandWithCoAuthors(ctx, proposal, nil, func(LandingReceipt) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	write("later.txt", "later committed work\n")
	git("add", "--", "later.txt")
	git("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Later unrelated work\n\nCo-Authored-By: Fixture Agent <fixture@example.invalid>")
	parent := git("rev-parse", "HEAD")
	write("other.txt", "unrelated staged\n")
	git("add", "--", "other.txt")
	write("other.txt", "unrelated working\n")
	staged := git("diff", "--cached", "--binary", "--", "other.txt")
	working := git("diff", "--binary", "--", "other.txt")
	write("modified.txt", "new edit\n")
	if _, err := CaptureInverse(ctx, proposal, landed); err == nil {
		t.Fatal("revert would discard a newer working edit")
	}
	git("add", "--", "modified.txt")
	write("modified.txt", "approved\n")
	if _, err := CaptureInverse(ctx, proposal, landed); err == nil {
		t.Fatal("revert would discard a newer staged edit")
	}
	git("add", "--", "modified.txt")
	inverse, err := CaptureInverse(ctx, proposal, landed)
	if err != nil {
		t.Fatal(err)
	}
	receipt := RevertReceipt{Snapshot: inverse, OriginalCommit: landed.Commit, LandingReceipt: LandingReceipt{Ref: landed.Ref}}
	inverseChange := inverseProposal(proposal, receipt)
	check := func(ctx context.Context) error { return checkInverseCurrent(ctx, inverse) }
	if _, err := landWithCheckAttributed(ctx, inverseChange, check, nil, func(LandingReceipt) error { return errors.New("receipt unavailable") }); err == nil || git("rev-parse", "HEAD") != parent {
		t.Fatal("inverse branch moved without receipt")
	}
	retained, err := landWithCheckAttributed(ctx, inverseChange, check, nil, func(LandingReceipt) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	receipt.LandingReceipt = retained
	if git("rev-parse", "HEAD^") != parent {
		t.Fatal("revert rewrote history or dropped the later commit")
	}
	if git("show", "HEAD:modified.txt") != "before" || git("show", "HEAD:later.txt") != "later committed work" {
		t.Fatal("inverse commit bytes incorrect")
	}
	observation, err := ObserveRevert(ctx, proposal, receipt)
	if err != nil || observation.State != "revert_repair_available" {
		t.Fatalf("missing interrupted revert observation: %+v %v", observation, err)
	}
	write("modified.txt", "concurrent working edit\n")
	if _, err := FinishRevert(ctx, proposal, receipt); err == nil {
		t.Fatal("recovery overwrote a newer working edit")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "modified.txt")); string(got) != "concurrent working edit\n" {
		t.Fatal("refused recovery changed working bytes")
	}
	write("modified.txt", "approved\n")
	observation, err = FinishRevert(ctx, proposal, receipt)
	if err != nil || observation.State != "reverted" {
		t.Fatalf("inverse recovery failed: %+v %v", observation, err)
	}
	if git("diff", "HEAD", "--", "modified.txt", "added.txt", "deleted.txt", "binary.bin") != "" {
		t.Fatal("selected files/index differ from inverse commit")
	}
	if git("diff", "--cached", "--binary", "--", "other.txt") != staged || git("diff", "--binary", "--", "other.txt") != working {
		t.Fatal("unrelated staged/working edits changed")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "binary.bin")); string(got) != "\x00before\x01" {
		t.Fatal("binary inverse changed raw bytes")
	}
	if _, err := CaptureInverse(ctx, proposal, landed); err == nil {
		t.Fatal("already reverted bytes accepted for another inverse")
	}
	if _, err := FinishRevert(ctx, proposal, receipt); err != nil {
		t.Fatalf("same receipt failed after completed recovery: %v", err)
	}
}
