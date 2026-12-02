package config_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func openStorage(t *testing.T, logs *bytes.Buffer) (*config.Authority, context.Context) {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	a := open(t, ctx, root, seed, log)
	t.Cleanup(func() { a.Close() })
	return a, ctx
}

// A profile that never saved storage settings reads the ruled defaults (gormlin:166).
func TestStorageDefaultsAreTheRuledOnes(t *testing.T) {
	want := seam.StorageSettings{DeleteCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 7, ArchiveTranscriptsAfterDays: 7,
		DeleteArchivedWorkJobsAfterDays: 0, DeleteArchivedTranscriptsAfterDays: 0,
		DeleteFinishedWorktreesAfterHours: 24, WorktreeCleanupEveryHours: 6} // Jeff 2026-12-01 worktree policy
	if got := config.DefaultStorageSettings(); got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}
	var logs bytes.Buffer
	a, ctx := openStorage(t, &logs)
	got, err := a.ReadStorageSettings(ctx)
	if err != nil || got != want {
		t.Fatalf("fresh profile reads %+v, %v; want the defaults", got, err)
	}
}

// Each field is refused outside 0..max with a plain sentence naming it; 0 (never) is valid.
func TestStorageValidationNamesTheField(t *testing.T) {
	if problems := config.ValidateStorageSettings(seam.StorageSettings{}); len(problems) != 0 {
		t.Fatalf("all-zero (never) settings refused: %+v", problems)
	}
	bad := config.DefaultStorageSettings()
	bad.DeleteCommandJobsAfterHours = -1
	bad.DeleteArchivedTranscriptsAfterDays = 1 << 30
	problems := config.ValidateStorageSettings(bad)
	if len(problems) != 2 || problems[0].Field != "delete_command_jobs_after_hours" || problems[1].Field != "delete_archived_transcripts_after_days" {
		t.Fatalf("problems = %+v, want the two bad fields in order", problems)
	}
	if !strings.Contains(problems[0].Message, "Delete finished commands after") || !strings.Contains(problems[0].Message, "hours") || !strings.Contains(problems[0].Message, "0 for never") {
		t.Fatalf("message not in plain words: %q", problems[0].Message)
	}
}

// Save stores the new values, logs what changed, survives a re-read, and saving the same values again writes nothing.
func TestStorageSaveRoundTripAndLog(t *testing.T) {
	var logs bytes.Buffer
	a, ctx := openStorage(t, &logs)
	next := config.DefaultStorageSettings()
	next.DeleteCommandJobsAfterHours = 48
	next.DeleteArchivedWorkJobsAfterDays = 90
	saved, changed, problems, err := a.SaveStorageSettings(ctx, next)
	if err != nil || len(problems) != 0 || saved != next {
		t.Fatalf("save = %+v %v %+v %v", saved, changed, problems, err)
	}
	if len(changed) != 2 || changed[0] != "delete_command_jobs_after_hours" || changed[1] != "delete_archived_work_jobs_after_days" {
		t.Fatalf("changed = %v", changed)
	}
	if got, err := a.ReadStorageSettings(ctx); err != nil || got != next {
		t.Fatalf("re-read = %+v, %v; want %+v", got, err, next)
	}
	line := logs.String()
	if !strings.Contains(line, `"msg":"storage settings saved"`) || !strings.Contains(line, "delete_command_jobs_after_hours 24->48") {
		t.Fatalf("no 'storage settings saved' line with the change in the log:\n%s", line)
	}
	before := a.Current().Revision
	if _, again, problems, err := a.SaveStorageSettings(ctx, next); err != nil || len(problems) != 0 || len(again) != 0 || a.Current().Revision != before {
		t.Fatalf("saving the same values changed %v (problems %+v, err %v, revision %d -> %d)", again, problems, err, before, a.Current().Revision)
	}
}

// A refused value stores nothing, even next to valid ones; an explicit 0 is kept as 0, not turned back into the default.
func TestStorageRefusalStoresNothingAndZeroStaysZero(t *testing.T) {
	var logs bytes.Buffer
	a, ctx := openStorage(t, &logs)
	bad := config.DefaultStorageSettings()
	bad.ArchiveWorkJobsAfterDays, bad.ArchiveTranscriptsAfterDays = 3, -5
	if _, changed, problems, err := a.SaveStorageSettings(ctx, bad); err != nil || len(problems) != 1 || problems[0].Field != "archive_transcripts_after_days" || len(changed) != 0 {
		t.Fatalf("refusal = %v %+v %v", changed, problems, err)
	}
	if got, _ := a.ReadStorageSettings(ctx); got != config.DefaultStorageSettings() {
		t.Fatalf("a refused save stored %+v", got)
	}
	never := seam.StorageSettings{}
	if _, _, problems, err := a.SaveStorageSettings(ctx, never); err != nil || len(problems) != 0 {
		t.Fatalf("saving all-never: %+v %v", problems, err)
	}
	if got, _ := a.ReadStorageSettings(ctx); got != never {
		t.Fatalf("explicit zeros read back as %+v, want all never", got)
	}
}
