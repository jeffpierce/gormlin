package review

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A landing stopped at its record step leaves the branch, the index and the
// working files as they were, and the read a cancel relies on says so.
func TestLandingStoppedBeforeItsRecordReadsBackAsNotApplied(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx, root := context.Background(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		value, err := gitFixture(ctx, root, args...)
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
	git("config", "user.email", "agent@example.invalid")
	git("config", "core.autocrlf", "false")
	write("chosen.txt", "old\n")
	git("add", "--", "chosen.txt")
	git("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Cancel fixture")
	write("chosen.txt", "approved\n")
	snapshot, err := Capture(ctx, root, []string{"chosen.txt"})
	if err != nil {
		t.Fatal(err)
	}
	proposal := Proposal{ID: "cancelled-approval", Intent: "Stop before applying", Snapshot: snapshot}
	indexPath := git("rev-parse", "--path-format=absolute", "--git-path", "index")
	before, index := git("rev-parse", "HEAD"), readFile(t, indexPath)
	stop := errors.New("landing cancelled")
	receipt, err := LandWithCoAuthors(ctx, proposal, nil, func(LandingReceipt) error { return stop })
	if !errors.Is(err, stop) || git("rev-parse", "HEAD") != before || !bytes.Equal(readFile(t, indexPath), index) {
		t.Fatalf("a stopped landing changed the repository: %v", err)
	}
	if _, err = os.Stat(indexPath + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("a stopped landing left the index lock: %v", err)
	}
	observed, err := ObserveLanding(ctx, proposal, LandingReceipt{Ref: receipt.Ref})
	if err != nil || observed.State != "not_applied" {
		t.Fatalf("the read after a stop does not match the state before the landing: %+v %v", observed, err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	value, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
