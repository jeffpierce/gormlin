package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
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
		var retainedStatus configFileStatusRetention
		publish := func(status configFileStatus) {
			status.Path, status.ObservedAt = path, time.Now().UTC()
			retainedStatus.remember(status)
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
			consumerFailed := len(receipt.ConsumerErrors) > 0
			if consumerFailed {
				status = consumerEffectFailureStatus(status)
			}
			pending = nil
			lastSeenDigest, lastFailureDigest = digest, ""
			staleDigest, staleAttempts = "", 0
			skipped := make([]string, 0, len(status.Skipped))
			skipped = fileIssueKeys(status.Skipped)
			if consumerFailed {
				log.Warn("configuration file saved but an active consumer did not apply the new effect", "effect", "saved_values_may_not_be_effective", "module", "config", "receipt", true,
					"cause", "consumer_effect_failed", "consumer_error_count", len(receipt.ConsumerErrors), "file_digest", digest,
					"command_id", commandID, "applied_keys", strings.Join(status.Applied, ","), "revision", revisionText(receipt.ResultingRevision))
			} else if status.Outcome == configFileApplied {
				log.Info("configuration file applied", "module", "config", "receipt", true, "source", "file", "file_digest", digest,
					"command_id", commandID, "applied_keys", strings.Join(status.Applied, ","), "revision", revisionText(receipt.ResultingRevision))
			} else if status.Outcome == configFileAbsent {
				log.Info("configuration file absent", "module", "config", "receipt", true, "outcome", status.Outcome,
					"effect", "current_settings_preserved", "file_digest", digest, "command_id", commandID,
					"revision", revisionText(receipt.ResultingRevision))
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
		// apply reads gormlin.json and applies a new occurrence of it. It
		// reports retry when it is waiting (an apply in flight, an unreadable
		// file or settings) and must be run again without a new change.
		apply := func() (retry bool) {
			// Resolve one exact in-flight command before checking the durable
			// handled digest or admitting a newer file occurrence.
			if !applyPending() {
				return true
			}
			input, report, err := config.ReadBootstrapFileReport(filepath.Dir(path))
			if err != nil {
				if watchCtx.Err() == nil && lastFailureDigest != "read" {
					log.Warn("configuration file read failed", "module", "config", "cause", "file_read_failed", "detail", safeConfigMessage(err.Error()))
					lastFailureDigest = "read"
					publish(configFileStatus{Outcome: configFileUnreadable,
						Message: "gormlin.json could not be read (" + safeConfigMessage(err.Error()) + "). Nothing changed."})
				}
				return true
			}
			if lastFailureDigest == "read" {
				lastFailureDigest = ""
				lastPublishedDigest = ""
			}
			if publishFileReadIssues(input.Digest, report, &lastIssueDigest, &lastPublishedDigest, log, publish) {
				return false
			}
			current, err := authority.Read(watchCtx)
			if watchCtx.Err() != nil {
				return false
			}
			if err != nil {
				key := "settings-read:" + input.Digest
				if lastFailureDigest != key {
					cause := configApplyCause(err, "")
					log.Warn("configuration file is waiting for readable settings", "module", "config", "cause", cause, "file_digest", input.Digest)
					lastFailureDigest = key
					publish(waitingForReadableSettings(input.Digest))
				}
				return true
			}
			if lastFailureDigest == "settings-read:"+input.Digest {
				lastFailureDigest, lastPublishedDigest = "", ""
			}
			if !config.BootstrapFileInputNeedsApply(current.Config, &input) {
				lastSeenDigest = input.Digest
				lastFailureDigest, gaveUpDigest = "", ""
				retainedStatus.republish(input.Digest, &lastPublishedDigest, publish, currentFileStatus(input.Digest, report))
				return false
			}
			if lastSeenDigest == input.Digest {
				if gaveUpDigest != input.Digest {
					retainedStatus.republish(input.Digest, &lastPublishedDigest, publish, unconfirmedFileResult(input.Digest))
					return false
				}
				written := configFileModTime(path)
				// Any different mtime is a new write: a clock step back can give
				// a later save an earlier mtime than the one we gave up on.
				if written.IsZero() || written.Equal(gaveUpModTime) {
					log.Debug("configuration file unchanged since giving up; not applying it again", "module", "config",
						"file_digest", input.Digest, "decision", "hold", "cause", "file_mtime_unchanged",
						"file_mtime", written, "gave_up_mtime", gaveUpModTime)
					retainedStatus.republish(input.Digest, &lastPublishedDigest, publish, exhaustedFileRetryStatus(input.Digest))
					return false
				}
				log.Info("configuration file written again after giving up; applying it again", "module", "config",
					"file_digest", input.Digest, "cause", "file_written_again", "file_mtime", written, "gave_up_mtime", gaveUpModTime)
				lastFailureDigest = ""
			}
			gaveUpDigest = ""
			rawDesired, err := authority.ReadRevision(watchCtx, current.Revision)
			if err != nil {
				// A newer revision or failed raw read must be observed before we
				// describe the exact settings this file would change.
				if watchCtx.Err() == nil && lastFailureDigest != "preview:"+input.Digest {
					cause := configApplyCause(err, "")
					log.Info("configuration file preview is waiting for the current settings revision", "module", "config",
						"file_digest", input.Digest, "cause", cause)
					lastFailureDigest = "preview:" + input.Digest
					publish(configFileStatus{FileDigest: input.Digest, Outcome: configFileWaiting,
						Message: "Settings changed while Gormlin was preparing the gormlin.json result. It will read the current settings and retry."})
				}
				return true
			}
			if watchCtx.Err() != nil {
				return false
			}
			if lastFailureDigest == "preview:"+input.Digest {
				lastFailureDigest, lastPublishedDigest = "", ""
			}
			preview := config.PreviewBootstrapFileInput(rawDesired.Config, &input)
			if legacyFileProvenanceOnly(preview) {
				status := appliedStatus(configFileStatus{FileDigest: input.Digest}, preview, report.Keys, &rawDesired.Revision)
				status.Message = "The unchanged gormlin.json has no saved per-key history. Current settings were preserved. To resolve safely, temporarily remove the file keys and save, then add back only the keys the file should override."
				lastSeenDigest, lastFailureDigest = input.Digest, ""
				log.Warn("configuration file values preserved because legacy per-key history is unavailable", "effect", "file_keys_not_reapplied_saved_values_preserved",
					"module", "config", "cause", "legacy_file_provenance_unknown", "file_digest", input.Digest,
					"skipped_keys", strings.Join(fileIssueKeys(status.Skipped), ","), "revision", revisionText(&rawDesired.Revision))
				publish(status)
				return false
			}
			lastSeenDigest = input.Digest
			command := seam.ConfigApplyCommand{CommandID: seam.OpaqueID("file-" + strings.TrimPrefix(input.Digest, "sha256:") + "-" + string(seam.NewOpaqueID())),
				ExpectedRevision: current.Revision, Source: "file", FileInput: &input}
			pending = &fileWatchPending{command: command, preview: preview, readIssues: report.Keys}
			return !applyPending()
		}
		// The file is read once now, then when the settings files watch sees
		// gormlin.json change, when the settings change (the applied status is
		// published again), and each second while an apply is waiting.
		fileChanged, filesDone := startSettingsFilesWatch(watchCtx, path, log)
		defer func() { <-filesDone }()
		wake := statewatch.NewSignal()
		statewatch.Relay(watchCtx.Done(), fileChanged.C(), wake)
		unsubscribe := authority.Subscribe(func(config.Snapshot) { wake.Raise() })
		defer unsubscribe()
		log.Info("configuration file watch started", "module", "config", "receipt", true,
			"wakes_on", "gormlin.json changed on disk, a settings change, a waiting apply's one-second retry")
		statewatch.Loop{Wake: wake.C(), Pass: func(now time.Time) time.Time {
			if apply() {
				return now.Add(time.Second)
			}
			return time.Time{}
		}}.Run(watchCtx)
	}()
	return func() { cancel(); <-done }
}
