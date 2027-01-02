package config

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SecurityEditGuard raises the operator's Ask card for a security edit that did
// not come from the operator's own hands. A nil error means the operator
// allowed exactly the described change; any error refuses it.
type SecurityEditGuard func(ctx context.Context, summary string) error

// operatorSources are the entry points a person drives directly. Every other
// source (an agent, an AI settings path, anything new) must pass the guard, so
// a new door is guarded until someone decides otherwise.
var operatorSources = map[string]bool{"admin": true, "cli": true, "permission_card": true}

// SetSecurityEditGuard installs the Ask-card guard. It is live: a later call
// replaces it.
func (a *Authority) SetSecurityEditGuard(guard SecurityEditGuard) {
	a.mu.Lock()
	a.securityGuard = guard
	a.mu.Unlock()
}

// guardSecurityEdit runs before a security patch is prepared. Operator sources
// pass; others need the operator's Ask-card approval of the exact change.
func (a *Authority) guardSecurityEdit(ctx context.Context, cmd seam.ConfigApplyCommand) error {
	if cmd.Patch.Security == nil || operatorSources[cmd.Source] {
		return nil
	}
	a.mu.RLock()
	guard := a.securityGuard
	a.mu.RUnlock()
	if guard == nil {
		a.log.Info("security edit refused", "module", "config", "receipt", true, "source", cmd.Source,
			"command_id", cmd.CommandID, "cause", "no_ask_card_available")
		return configError(seam.CodeConfigInvalid, "security_edit_needs_ask",
			"A security change from "+cmd.Source+" needs the operator's approval, and no approval card is available.")
	}
	current, err := a.Read(ctx)
	if err != nil {
		return err
	}
	// A change prepared from an older section is refused before the operator is
	// asked: the card would list what the stale section undoes, not the edit.
	if problem := securityBaseProblem(cmd, current.Config.Security); problem != "" {
		a.log.Info("security edit refused", "module", "config", "receipt", true, "source", cmd.Source,
			"command_id", cmd.CommandID, "revision", current.Revision, "cause", problem)
		return configError(seam.CodeConfigConflict, "security_base_stale", problem)
	}
	summary := SecurityEditSummary(current.Config.Security, *cmd.Patch.Security)
	if err := guard(ctx, "Source "+cmd.Source+" wants to change security settings.\n"+summary); err != nil {
		a.log.Info("security edit declined", "module", "config", "receipt", true, "source", cmd.Source,
			"command_id", cmd.CommandID, "cause", err.Error())
		return configError(seam.CodeConfigInvalid, "security_edit_declined", "The security change was not approved: "+err.Error())
	}
	if recheck := securityRecheck(ctx); recheck != nil {
		if err := recheck(ctx); err != nil {
			a.log.Info("security edit refused after approval", "module", "config", "receipt", true, "source", cmd.Source,
				"command_id", cmd.CommandID, "cause", err.Error())
			return configError(seam.CodeConfigInvalid, "security_edit_recheck_failed", "The security change was approved but could not be applied: "+err.Error())
		}
	}
	a.log.Info("security edit approved", "module", "config", "receipt", true, "source", cmd.Source, "command_id", cmd.CommandID)
	return nil
}

// logSecurityApplied is the durable receipt for a committed security change:
// who asked, the resulting revision and the size of each table, never contents.
func (a *Authority) logSecurityApplied(fresh *PreparedControlChange) {
	cmd, receipt := fresh.command, fresh.receipt
	if (cmd.Patch.Security == nil && cmd.Patch.AlwaysAllow == nil) || receipt.Outcome != "applied" || fresh.next == nil {
		return
	}
	var resulting uint64
	if receipt.ResultingRevision != nil {
		resulting = *receipt.ResultingRevision
	}
	s := fresh.next.Config.Security
	a.log.Info("security settings committed", "module", "config", "receipt", true, "source", cmd.Source,
		"command_id", cmd.CommandID, "resulting_revision", resulting,
		"rules", len(s.Permissions), "sandboxes", len(s.Sandboxes), "egress", len(s.Egress))
}

// SecurityEditSummary lists what a replacement of the section would change,
// bounded so a large rule table still fits on a card. Changed sandbox rows are
// always listed in full.
func SecurityEditSummary(before, after seam.SecurityConfig) string {
	var lines []string
	index := func(rules []seam.PermissionRule) map[string]seam.PermissionLevel {
		m := make(map[string]seam.PermissionLevel, len(rules))
		for _, rule := range rules {
			m[SecurityRuleKey(rule)] = rule.Level
		}
		return m
	}
	was, now := index(before.Permissions), index(after.Permissions)
	for _, rule := range after.Permissions {
		key := SecurityRuleKey(rule)
		prior, existed := was[key]
		switch {
		case !existed:
			lines = append(lines, fmt.Sprintf("+ rule %s => %s", key, rule.Level))
		case prior != rule.Level:
			lines = append(lines, fmt.Sprintf("~ rule %s: %s => %s", key, prior, rule.Level))
		}
	}
	for _, rule := range before.Permissions {
		if _, kept := now[SecurityRuleKey(rule)]; !kept {
			lines = append(lines, fmt.Sprintf("- rule %s (%s)", SecurityRuleKey(rule), rule.Level))
		}
	}
	if fmt.Sprint(before.Egress) != fmt.Sprint(after.Egress) {
		lines = append(lines, fmt.Sprintf("egress: %d => %d entries, changed", len(before.Egress), len(after.Egress)))
	}
	// Rule and egress lines stay bounded so a large table fits on a card. The
	// changed sandbox rows are never cut: the operator must see every agent
	// whose confinement the change touches.
	const maxLines = 12
	if len(lines) > maxLines {
		extra := len(lines) - maxLines
		lines = append(lines[:maxLines], fmt.Sprintf("... and %d more changes", extra))
	}
	lines = append(lines, sandboxChangeLines(before.Sandboxes, after.Sandboxes)...)
	if len(lines) == 0 {
		return "No effective change."
	}
	return strings.Join(lines, "\n")
}
