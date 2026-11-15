package main

import (
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
)

// publishFileReadIssues keeps key diagnostics digest-scoped while allowing a
// readable invalid occurrence to replace an earlier unreadable status.
func publishFileReadIssues(digest string, report config.FileReport, lastIssueDigest, lastPublishedDigest *string,
	log *slog.Logger, publish func(configFileStatus)) bool {
	newIssueDigest := digest != *lastIssueDigest
	if newIssueDigest {
		for _, issue := range report.Keys {
			log.Warn("configuration file key skipped", "effect", "that_file_key_is_ignored", "module", "config", "field", issue.Key,
				"cause", issue.Cause, "detail", issue.Detail, "file_digest", digest)
		}
		*lastIssueDigest = digest
	}
	if report.Invalid == nil {
		return false
	}
	if *lastPublishedDigest != digest {
		if newIssueDigest {
			log.Warn("configuration file is not valid JSON", "effect", "file_ignored_previous_settings_stay", "module", "config",
				"file_digest", digest, "cause", report.Invalid.Cause, "detail", report.Invalid.Detail)
		}
		publish(configFileStatus{FileDigest: digest, Outcome: configFileRejected, Skipped: []config.FileIssue{*report.Invalid},
			Message: report.Invalid.Detail + ". Nothing changed; the previous settings stay in effect."})
	}
	return true
}

func waitingForReadableSettings(digest string) configFileStatus {
	return configFileStatus{FileDigest: digest, Outcome: configFileWaiting,
		Message: "gormlin.json was read, but current settings are temporarily unavailable. Gormlin will retry without repeating the file edit."}
}

func unconfirmedFileResult(digest string) configFileStatus {
	return configFileStatus{FileDigest: digest, Outcome: configFileWaiting,
		Message: "Gormlin has not confirmed the earlier file result. It will not repeat a possibly completed edit; save the file again to retry."}
}

func exhaustedFileRetryStatus(digest string) configFileStatus {
	return configFileStatus{FileDigest: digest, Outcome: configFileRejected,
		Message: "The earlier file edit reached its retry limit. Save gormlin.json again to retry it."}
}

// currentFileStatus describes an occurrence that needs no apply, not whether
// live settings still equal the file after later Admin or consumer changes.
func currentFileStatus(digest string, report config.FileReport) configFileStatus {
	status := configFileStatus{FileDigest: digest, Outcome: configFileCurrent, Skipped: report.Keys}
	switch {
	case report.Absent:
		status.Outcome = configFileAbsent
		status.Message = "There is no gormlin.json in the data folder; current settings were left unchanged."
	case len(report.Keys) > 0:
		status.Message = "gormlin.json has settings Gormlin ignores: " + issueSummary(report.Keys, 3) + "."
	default:
		status.Message = "The current gormlin.json occurrence was already handled; current settings were left unchanged."
	}
	return status
}

func configFileModTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
