package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// fileWatchPending is one exact in-flight file command with the explanation
// computed from the same bytes, so the outcome names what really landed.
type fileWatchPending struct {
	command    seam.ConfigApplyCommand
	preview    config.FileApplyPreview
	readIssues []config.FileIssue
}

// fileStaleRetries bounds how often one file occurrence is rebuilt against
// a newer revision when an Admin, AI or CLI settings commit lands between the
// watcher's read and its apply. Each retry re-reads the file and the current
// settings, so a later attempt applies exactly what is on disk then. After the
// last retry the occurrence waits for the file to be written again.
const fileStaleRetries = 5

func startConfigFileWatch(ctx context.Context, authority *config.Authority, path string, log *slog.Logger) func() {
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		lastIssueDigest, lastFailureDigest := "", ""
		lastSeenDigest, lastPublishedDigest := "", ""
		staleDigest, staleAttempts := "", 0
		// The occurrence that gave up after the stale retries, and the file's
		// write time then: a later write retries it even with the same bytes.
		gaveUpDigest, gaveUpModTime := "", time.Time{}
		var pending *fileWatchPending
		publish := func(status configFileStatus) {
			status.Path, status.ObservedAt = path, time.Now().UTC()
			configFileObservations.Publish(status)
			lastPublishedDigest = status.FileDigest
		}
		applyPending := func() bool {
			if pending == nil {
				return true
			}
			digest := pending.command.FileInput.Digest
			commandID := string(pending.command.CommandID)
			receipt, err := authority.ApplyConfig(watchCtx, pending.command)
			if err != nil {
				if watchCtx.Err() == nil && lastFailureDigest != digest {
					cause := configApplyCause(err, receipt.ErrorCode)
					log.Warn("configuration file apply pending", "effect", "file_edit_not_applied_retrying_each_second", "module", "config", "file_digest", digest,
						"command_id", commandID, "cause", cause)
					lastFailureDigest = digest
					publish(configFileStatus{FileDigest: digest, CommandID: commandID, Outcome: configFileWaiting,
						Message: "The gormlin.json edit is waiting to be applied (" + cause + "); Gormlin retries it every second."})
				}
				return false
			}
			if receipt.Outcome == "rejected" && receipt.ErrorCode == seam.CodeConfigStale {
				// The file edit itself is fine; another settings commit moved
				// the revision first. Rebuild it against the new revision
				// (same tick) instead of dropping a valid edit.
				pending = nil
				if staleDigest != digest {
					staleDigest, staleAttempts = digest, 0
				}
				staleAttempts++
				expected, observed := receipt.ExpectedRevision, receipt.ObservedRevision
				if staleAttempts <= fileStaleRetries {
					// The occurrence was marked seen when its command was
					// built; un-see it so the next read rebuilds it.
					if lastSeenDigest == digest {
						lastSeenDigest = ""
					}
					log.Info("configuration file apply raced another settings change; retrying against the new revision", "module", "config",
						"file_digest", digest, "command_id", commandID, "cause", "config_stale", "expected_revision", expected,
						"observed_revision", observed, "attempt", staleAttempts, "max_attempts", fileStaleRetries)
					publish(configFileStatus{FileDigest: digest, CommandID: commandID, Outcome: configFileWaiting,
						Message: fmt.Sprintf("Settings changed elsewhere while the gormlin.json edit was being applied; Gormlin is applying it again against the new settings (attempt %d of %d).", staleAttempts, fileStaleRetries)})
					return true
				}
				lastSeenDigest, lastFailureDigest = digest, digest
				staleDigest, staleAttempts = "", 0
				gaveUpDigest, gaveUpModTime = digest, configFileModTime(path)
				log.Warn("configuration file edit gave up after repeated settings races", "effect", "file_edit_not_applied", "module", "config", "receipt", true,
					"file_digest", digest, "command_id", commandID, "cause", "config_stale_retries_exhausted", "attempts", fileStaleRetries,
					"observed_revision", observed)
				publish(configFileStatus{FileDigest: digest, CommandID: commandID, Outcome: configFileRejected,
					Message: fmt.Sprintf("The gormlin.json edit was not applied: settings kept changing elsewhere (Admin, AI or another command) while Gormlin applied it, %d times in a row. Nothing from the file changed; save gormlin.json again to retry.", fileStaleRetries)})
				return true
			}
			if receipt.Outcome == "rejected" {
				pending = nil
				lastSeenDigest = digest
				if lastFailureDigest != digest {
					cause := configApplyCause(nil, receipt.ErrorCode)
					message := safeConfigMessage(receipt.Message)
					log.Warn("configuration file edit rejected", "effect", "file_edit_not_applied", "module", "config", "file_digest", digest,
						"command_id", commandID, "cause", cause, "detail", message)
					lastFailureDigest = digest
					publish(configFileStatus{FileDigest: digest, CommandID: commandID, Outcome: configFileRejected,
						Message: "The gormlin.json edit was rejected: " + message + ". Nothing changed; the previous settings stay in effect."})
				}
				return true
			}
			if receipt.Outcome != "applied" {
				if watchCtx.Err() == nil && lastFailureDigest != digest {
					log.Warn("configuration file apply pending", "effect", "file_edit_not_applied_retrying_each_second", "module", "config", "file_digest", digest,
						"command_id", commandID, "cause", "apply_pending")
					lastFailureDigest = digest
					publish(configFileStatus{FileDigest: digest, CommandID: commandID, Outcome: configFileWaiting,
						Message: "The gormlin.json edit is waiting to be applied; Gormlin retries it every second."})
				}
				return false
			}
			status := appliedStatus(configFileStatus{FileDigest: digest, CommandID: commandID}, pending.preview, pending.readIssues, receipt.ResultingRevision)
			pending = nil
			lastSeenDigest, lastFailureDigest = digest, ""
			staleDigest, staleAttempts = "", 0
			skipped := make([]string, 0, len(status.Skipped))
			for _, issue := range status.Skipped {
				skipped = append(skipped, issue.Key+":"+issue.Cause)
			}
			if status.Outcome == configFileApplied {
				log.Info("configuration file applied", "module", "config", "receipt", true, "source", "file", "file_digest", digest,
					"command_id", commandID, "applied_keys", strings.Join(status.Applied, ","), "revision", revisionText(receipt.ResultingRevision))
			} else {
				// A degradation: the revision advanced but not everything in the
				// file landed. The skipped keys and causes are named here.
				log.Warn("configuration file not fully applied", "effect", "file_keys_listed_as_skipped_not_applied", "cause", "some_file_keys_invalid", "module", "config", "receipt", true, "outcome", status.Outcome,
					"file_digest", digest, "command_id", commandID, "applied_keys", strings.Join(status.Applied, ","),
					"skipped_keys", strings.Join(skipped, ","), "revision", revisionText(receipt.ResultingRevision))
			}
			publish(status)
			return true
		}
		apply := func() {
			// Resolve one exact in-flight command before checking the durable
			// handled digest or admitting a newer file occurrence.
			if !applyPending() {
				return
			}
			input, report, err := config.ReadBootstrapFileReport(filepath.Dir(path))
			if err != nil {
				if watchCtx.Err() == nil && lastFailureDigest != "read" {
					log.Warn("configuration file read failed", "module", "config", "cause", "file_read_failed", "detail", safeConfigMessage(err.Error()))
					lastFailureDigest = "read"
					publish(configFileStatus{Outcome: configFileUnreadable,
						Message: "gormlin.json could not be read (" + safeConfigMessage(err.Error()) + "). Nothing changed."})
				}
				return
			}
			if lastFailureDigest == "read" {
				lastFailureDigest = ""
			}
			if input.Digest != lastIssueDigest {
				for _, issue := range report.Keys {
					log.Warn("configuration file key skipped", "effect", "that_file_key_is_ignored", "module", "config", "field", issue.Key, "cause", issue.Cause,
						"detail", issue.Detail, "file_digest", input.Digest)
				}
				lastIssueDigest = input.Digest
				if report.Invalid != nil {
					// Applying an unparseable file as "no keys" would erase the
					// per-key layer and later reassert stale file values over
					// Admin edits; the file is refused as a whole instead.
					log.Warn("configuration file is not valid JSON", "effect", "file_ignored_previous_settings_stay", "module", "config", "file_digest", input.Digest,
						"cause", report.Invalid.Cause, "detail", report.Invalid.Detail)
					publish(configFileStatus{FileDigest: input.Digest, Outcome: configFileRejected,
						Skipped: []config.FileIssue{*report.Invalid},
						Message: report.Invalid.Detail + ". Nothing changed; the previous settings stay in effect."})
				}
			}
			if report.Invalid != nil {
				return
			}
			current, err := authority.Read(watchCtx)
			if err != nil || watchCtx.Err() != nil {
				return
			}
			if !config.BootstrapFileInputNeedsApply(current.Config, &input) {
				lastSeenDigest = input.Digest
				lastFailureDigest, gaveUpDigest = "", ""
				if lastPublishedDigest != input.Digest {
					publish(currentFileStatus(input.Digest, report))
				}
				return
			}
			if lastSeenDigest == input.Digest {
				if gaveUpDigest != input.Digest {
					return
				}
				written := configFileModTime(path)
				if written.IsZero() || !written.After(gaveUpModTime) {
					return
				}
				log.Info("configuration file written again after giving up; applying it again", "module", "config",
					"file_digest", input.Digest, "cause", "file_written_again")
				lastFailureDigest = ""
			}
			gaveUpDigest = ""
			lastSeenDigest = input.Digest
			command := seam.ConfigApplyCommand{CommandID: seam.OpaqueID("file-" + strings.TrimPrefix(input.Digest, "sha256:") + "-" + string(seam.NewOpaqueID())),
				ExpectedRevision: current.Revision, Source: "file", FileInput: &input}
			pending = &fileWatchPending{command: command, preview: config.PreviewBootstrapFileInput(current.Config, &input), readIssues: report.Keys}
			_ = applyPending()
		}
		apply()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				apply()
			}
		}
	}()
	return func() { cancel(); <-done }
}

// configFileModTime is the file's last write time, or the zero time when it
// cannot be read.
func configFileModTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// currentFileStatus describes a file that needs no apply: absent, or equal
// to what is already applied, still naming keys Gormlin ignores in it.
func currentFileStatus(digest string, report config.FileReport) configFileStatus {
	status := configFileStatus{FileDigest: digest, Outcome: configFileCurrent, Skipped: report.Keys}
	switch {
	case report.Absent:
		status.Outcome = configFileAbsent
		status.Message = "There is no gormlin.json in the data folder; settings come from Admin."
	case len(report.Keys) > 0:
		status.Message = "gormlin.json has settings Gormlin ignores: " + issueSummary(report.Keys, 3) + "."
	default:
		status.Message = "gormlin.json matches the settings in effect."
	}
	return status
}

func configApplyCause(err error, code seam.Code) string {
	if code != "" {
		return string(code)
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			return typed.UnderlyingCause.Type
		}
		return string(typed.Code)
	}
	return "apply_failed"
}
