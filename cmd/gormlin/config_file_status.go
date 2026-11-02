package main

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Outcomes of one observed gormlin.json occurrence, as the page shows them.
const (
	configFileApplied          = "applied"
	configFilePartiallyApplied = "partially_applied"
	configFileNotApplied       = "not_applied"
	configFileRejected         = "rejected"
	configFileUnreadable       = "unreadable"
	configFileWaiting          = "waiting"
	configFileAbsent           = "absent"
	configFileCurrent          = "current"
)

// configFileStatus is the operator-facing result of the latest observed
// gormlin.json occurrence. It names keys and reasons, never values.
type configFileStatus struct {
	Sequence   uint64             `json:"sequence"`
	Path       string             `json:"path"`
	ObservedAt time.Time          `json:"observed_at"`
	FileDigest string             `json:"file_digest,omitempty"`
	Outcome    string             `json:"outcome"`
	Revision   *uint64            `json:"revision,omitempty"`
	CommandID  string             `json:"command_id,omitempty"`
	Applied    []string           `json:"applied_keys"`
	Skipped    []config.FileIssue `json:"skipped"`
	Message    string             `json:"message"`
}

// configFileStatusBoard holds the latest outcome for diagnostics and pushes
// each new one to the page. One host process watches one file.
type configFileStatusBoard struct {
	mu      sync.Mutex
	current *configFileStatus
	seq     uint64
	publish func(configFileStatus)
}

var configFileObservations = &configFileStatusBoard{}

func (b *configFileStatusBoard) Current() seam.HostConfigFileDiagnostics {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.current == nil {
		return seam.HostConfigFileDiagnostics{Outcome: seam.ConfigFileNotObserved, Message: "The watched gormlin.json has not been read yet."}
	}
	status := *b.current
	skipped := make([]seam.HostConfigFileIssue, 0, len(status.Skipped))
	for _, issue := range status.Skipped {
		skipped = append(skipped, seam.HostConfigFileIssue{Key: issue.Key, Cause: issue.Cause, Detail: issue.Detail})
	}
	observed := status.ObservedAt
	return seam.HostConfigFileDiagnostics{Outcome: seam.HostConfigFileOutcome(status.Outcome), Message: status.Message,
		Sequence: status.Sequence, Path: status.Path, ObservedAt: &observed, FileDigest: status.FileDigest,
		Revision: status.Revision, CommandID: status.CommandID, AppliedKeys: status.Applied, Skipped: skipped}
}

func (b *configFileStatusBoard) Publish(status configFileStatus) {
	b.mu.Lock()
	b.seq++
	status.Sequence = b.seq
	if status.Applied == nil {
		status.Applied = []string{}
	}
	if status.Skipped == nil {
		status.Skipped = []config.FileIssue{}
	}
	b.current = &status
	publish := b.publish
	b.mu.Unlock()
	if publish != nil {
		publish(status)
	}
}

// SetPublisher routes later outcomes to fn and returns the latest one so a
// newly attached page can be brought up to date.
func (b *configFileStatusBoard) SetPublisher(fn func(configFileStatus)) *configFileStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.publish = fn
	if b.current == nil {
		return nil
	}
	copy := *b.current
	return &copy
}

// attachConfigFileStatus routes later gormlin.json outcomes to the page's
// router and brings a newly ready (or reloaded) page up to date.
func attachConfigFileStatus(router *bridge.Router, log *slog.Logger) {
	if router == nil {
		return
	}
	post := func(status configFileStatus) {
		if err := router.PostConfigFileStatus(status); err != nil {
			log.Error("configuration file status could not reach the page", "module", "config",
				"sequence", status.Sequence, "outcome", status.Outcome, "cause", err.Error())
		}
	}
	if latest := configFileObservations.SetPublisher(post); latest != nil {
		post(*latest)
	}
}

var configMessageSecret = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|password|secret|authorization|bearer)\b\s*[:=]?\s*[^\s,;]+`)

// safeConfigMessage bounds and redacts authority text before it reaches the
// page or the log.
func safeConfigMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	message = configMessageSecret.ReplaceAllString(message, "$1 [redacted]")
	if runes := []rune(message); len(runes) > 300 {
		message = string(runes[:299]) + "…"
	}
	return message
}

func issueSummary(issues []config.FileIssue, limit int) string {
	parts := make([]string, 0, len(issues))
	for i, issue := range issues {
		if i == limit {
			parts = append(parts, fmt.Sprintf("and %d more", len(issues)-limit))
			break
		}
		parts = append(parts, issue.Detail)
	}
	return strings.Join(parts, "; ")
}

func revisionText(revision *uint64) string {
	if revision == nil {
		return "unavailable"
	}
	return fmt.Sprint(*revision)
}

// appliedStatus classifies a committed file apply: every changed key that
// was not skipped landed; the skipped ones are named with their reasons.
func appliedStatus(base configFileStatus, preview config.FileApplyPreview, readIssues []config.FileIssue, revision *uint64) configFileStatus {
	skippedKeys := make(map[string]bool, len(preview.Skipped))
	for _, issue := range preview.Skipped {
		skippedKeys[issue.Key] = true
	}
	for _, key := range preview.Changed {
		if !skippedKeys[key] {
			base.Applied = append(base.Applied, key)
		}
	}
	base.Skipped = append(append([]config.FileIssue(nil), readIssues...), preview.Skipped...)
	base.Revision = revision
	rev := revisionText(revision)
	switch {
	case len(base.Skipped) == 0 && len(base.Applied) > 0:
		base.Outcome = configFileApplied
		base.Message = fmt.Sprintf("gormlin.json applied (configuration revision %s): %s.", rev, strings.Join(base.Applied, ", "))
	case len(base.Applied) > 0:
		base.Outcome = configFilePartiallyApplied
		base.Message = fmt.Sprintf("gormlin.json partly applied (configuration revision %s): %s applied; skipped: %s.", rev, strings.Join(base.Applied, ", "), issueSummary(base.Skipped, 3))
	case len(base.Skipped) > 0:
		base.Outcome = configFileNotApplied
		base.Message = "gormlin.json changed, but nothing in it was applied: " + issueSummary(base.Skipped, 3) + "."
	case base.FileDigest == "absent":
		base.Outcome = configFileAbsent
		base.Message = "gormlin.json was removed; the settings in effect are unchanged."
	default:
		base.Outcome = configFileApplied
		base.Message = fmt.Sprintf("gormlin.json read (configuration revision %s); no setting changed.", rev)
	}
	return base
}
