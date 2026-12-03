package palace

// checkpoint_helpers_test.go - checkpoint test helpers with no build tag:
// engine_published_test.go (untagged, so also built with -tags palacescale for
// the scale harness) uses them, and the !palacescale checkpoint tests share
// them. Moved verbatim from journal_checkpoint_onlock_temp_test.go and
// journal_checkpoint_trim_cohort_test.go at the wave join.

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// blockCheckpointRename makes every on-lock snapshot rename fail with a
// distinctive error until the returned func (also run at cleanup) restores
// os.Rename. Tests using it are not parallel: renameSnapshot is a package var.
func blockCheckpointRename(t *testing.T) (error, func()) {
	t.Helper()
	blocked := errors.New("test: checkpoint rename blocked")
	restore := func() { renameSnapshot = os.Rename }
	t.Cleanup(restore)
	renameSnapshot = func(string, string) error { return blocked }
	return blocked, restore
}

// requireNoCheckpointTemps fails when dir holds any main.*.tmp (the old fixed
// main.gob.tmp or a per-attempt main.<seq>-<hex>.gob.checkpoint.tmp).
func requireNoCheckpointTemps(t *testing.T, dir string) {
	t.Helper()
	if left, err := filepath.Glob(filepath.Join(dir, "main.*.tmp")); err != nil || len(left) != 0 {
		t.Fatalf("checkpoint temps left in the store dir (glob main.*.tmp): %v, %v", left, err)
	}
}

// requireCheckpointErrorWith: the on-lock checkpoint failure ERROR for trigger
// carries cause's text, so the real cause reaches the log.
func requireCheckpointErrorWith(t *testing.T, logs, trigger string, cause error) {
	t.Helper()
	line := regexp.MustCompile(`level=ERROR msg="palace checkpoint failed" .*trigger=` + trigger + ` off_lock=false error="` + regexp.QuoteMeta(cause.Error()) + `"`)
	if !line.MatchString(logs) {
		t.Fatalf("the checkpoint failure ERROR did not carry %q:\n%s", cause, checkpointLines(logs))
	}
}

// checkpointLines is the checkpoint log lines, for a failure message.
func checkpointLines(text string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "palace checkpoint") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
