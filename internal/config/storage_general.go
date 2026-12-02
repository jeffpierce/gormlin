package config

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Storage retention defaults (gormlin:166). Hours or days as the setting says; 0 means never.
// Archiving moves a job's files out of the hot directories unchanged and gzips a conversation's transcript;
// both stay readable. A finished command job is deleted a day after it finished (gormlin:199: its result is
// already in its conversation); archived work jobs and archived transcripts are kept until the person sets a number.
const (
	defaultDeleteCommandJobsAfterHours        = 24
	defaultArchiveWorkJobsAfterDays           = 7
	defaultArchiveTranscriptsAfterDays        = 7
	defaultDeleteArchivedWorkJobsAfterDays    = 0
	defaultDeleteArchivedTranscriptsAfterDays = 0

	maxStorageHours = 24 * 365 * 10
	maxStorageDays  = 365 * 10
)

// DefaultStorageSettings returns the ruled default thresholds.
func DefaultStorageSettings() seam.StorageSettings {
	return seam.StorageSettings{
		DeleteCommandJobsAfterHours:        defaultDeleteCommandJobsAfterHours,
		ArchiveWorkJobsAfterDays:           defaultArchiveWorkJobsAfterDays,
		ArchiveTranscriptsAfterDays:        defaultArchiveTranscriptsAfterDays,
		DeleteArchivedWorkJobsAfterDays:    defaultDeleteArchivedWorkJobsAfterDays,
		DeleteArchivedTranscriptsAfterDays: defaultDeleteArchivedTranscriptsAfterDays,
		DeleteFinishedWorktreesAfterHours:  seam.DefaultDeleteFinishedWorktreesAfterHours,
		WorktreeCleanupEveryHours:          seam.DefaultWorktreeCleanupEveryHours,
	}
}

// storageSettings is the effective thresholds: a profile that never saved any (nil)
// gets the defaults, and an explicit 0 stays 0 (never, or startup-only for worktree sweeps).
func storageSettings(c Config) seam.StorageSettings {
	if c.Storage == nil {
		return DefaultStorageSettings()
	}
	return *c.Storage
}

func cloneStorage(value *seam.StorageSettings) *seam.StorageSettings {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// keepTranscriptsField is the one yes/no setting; it is named in "changed" like the numbers.
const keepTranscriptsField = "keep_superseded_run_transcripts"

type storageField struct {
	json  string // the wire name, also what a problem names
	label string // what the person sees on the page
	unit  string
	max   int
	get   func(*seam.StorageSettings) *int
}

var storageFields = []storageField{
	{"delete_command_jobs_after_hours", "Delete finished commands after", "hours", maxStorageHours, func(s *seam.StorageSettings) *int { return &s.DeleteCommandJobsAfterHours }},
	{"archive_work_jobs_after_days", "Archive child, DAG and goal jobs after", "days", maxStorageDays, func(s *seam.StorageSettings) *int { return &s.ArchiveWorkJobsAfterDays }},
	{"archive_transcripts_after_days", "Archive conversations after", "days", maxStorageDays, func(s *seam.StorageSettings) *int { return &s.ArchiveTranscriptsAfterDays }},
	{"delete_archived_work_jobs_after_days", "Delete archived child, DAG and goal jobs after", "days", maxStorageDays, func(s *seam.StorageSettings) *int { return &s.DeleteArchivedWorkJobsAfterDays }},
	{"delete_archived_transcripts_after_days", "Delete archived conversations after", "days", maxStorageDays, func(s *seam.StorageSettings) *int { return &s.DeleteArchivedTranscriptsAfterDays }},
	{"delete_finished_worktrees_after_hours", "Delete finished DAG worktrees after", "hours", maxStorageHours, func(s *seam.StorageSettings) *int { return &s.DeleteFinishedWorktreesAfterHours }},
	{"worktree_cleanup_every_hours", "Check for finished DAG worktrees every", "hours", maxStorageHours, func(s *seam.StorageSettings) *int { return &s.WorktreeCleanupEveryHours }},
}

// ValidateStorageSettings returns one plain-words problem per refused field; none means admissible.
func ValidateStorageSettings(settings seam.StorageSettings) []seam.StorageFieldProblem {
	problems := []seam.StorageFieldProblem{}
	for _, f := range storageFields {
		if v := *f.get(&settings); v < 0 || v > f.max {
			zero := "never"
			if f.json == "worktree_cleanup_every_hours" {
				zero = "startup only"
			}
			problems = append(problems, seam.StorageFieldProblem{Field: f.json,
				Message: fmt.Sprintf("%s: enter a whole number of %s from 1 to %d, or 0 for %s.", f.label, f.unit, f.max, zero)})
		}
	}
	return problems
}

func validateStorage(c Config) error {
	if problems := ValidateStorageSettings(storageSettings(c)); len(problems) > 0 {
		return &FieldError{Field: "storage." + problems[0].Field, Reason: problems[0].Message}
	}
	return nil
}

func applyStorageSettings(c Config, settings seam.StorageSettings) (Config, error) {
	if problems := ValidateStorageSettings(settings); len(problems) > 0 {
		return Config{}, invalidPolicy(problems[0].Message)
	}
	c.Storage = &settings
	return c, nil
}

func storageChanged(before, after seam.StorageSettings) []string {
	changed := []string{}
	for _, f := range storageFields {
		if *f.get(&before) != *f.get(&after) {
			changed = append(changed, f.json)
		}
	}
	if before.KeepSupersededRunTranscripts != after.KeepSupersededRunTranscripts {
		changed = append(changed, keepTranscriptsField)
	}
	return changed
}

// storageChanges renders "field old->new" for each changed field, for the log.
func storageChanges(before, after seam.StorageSettings, changed []string) []string {
	out := make([]string, 0, len(changed))
	for _, f := range storageFields {
		for _, name := range changed {
			if name == f.json {
				out = append(out, fmt.Sprintf("%s %d->%d", f.json, *f.get(&before), *f.get(&after)))
			}
		}
	}
	for _, name := range changed {
		if name == keepTranscriptsField {
			out = append(out, fmt.Sprintf("%s %t->%t", name, before.KeepSupersededRunTranscripts, after.KeepSupersededRunTranscripts))
		}
	}
	return out
}

// DefaultStorageSettings satisfies seam.StorageSettingsControl.
func (a *Authority) DefaultStorageSettings() seam.StorageSettings { return DefaultStorageSettings() }

// ReadStorageSettings is the saved retention thresholds (defaults when never saved).
func (a *Authority) ReadStorageSettings(ctx context.Context) (seam.StorageSettings, error) {
	snapshot, err := a.Read(ctx)
	if err != nil {
		return seam.StorageSettings{}, err
	}
	return storageSettings(snapshot.Config), nil
}

// SaveStorageSettings stores the thresholds on top of the latest stored configuration: no
// expected revision, the last save wins. A stale-revision refusal from a concurrent writer
// is retried on the new revision, because the person's choice does not depend on it. A refused
// value comes back as problems and nothing is stored. Saving what is already stored writes nothing.
func (a *Authority) SaveStorageSettings(ctx context.Context, settings seam.StorageSettings) (seam.StorageSettings, []string, []seam.StorageFieldProblem, error) {
	before, err := a.ReadStorageSettings(ctx)
	if err != nil {
		return seam.StorageSettings{}, nil, nil, err
	}
	if problems := ValidateStorageSettings(settings); len(problems) > 0 {
		return before, nil, problems, nil
	}
	changed := storageChanged(before, settings)
	if len(changed) == 0 {
		return before, changed, nil, nil
	}
	receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin-storage", Patch: seam.ConfigPatch{Storage: cloneStorage(&settings)}})
	if err != nil {
		return before, nil, nil, err
	}
	if receipt.Outcome != "applied" {
		return before, nil, nil, seam.TypedError{Code: receipt.ErrorCode, Message: receipt.Message}
	}
	a.log.Info("storage settings saved", slog.String("module", "config"), slog.Any("changed", changed), slog.Any("changes", storageChanges(before, settings, changed)), slog.Any("resulting_revision", receipt.ResultingRevision))
	return settings, changed, nil, nil
}

var _ seam.StorageSettingsControl = (*Authority)(nil)
