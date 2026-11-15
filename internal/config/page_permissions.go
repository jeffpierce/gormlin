package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	PagePermissionAllow = "allow"
	PagePermissionBlock = "block"
	maxPagePermissions  = 2000
)

var pagePermissionName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// PagePermissionDecision returns the stored decision for an exact origin and
// permission name, or "" when none is stored. A stored rule with a decision
// other than allow or block is returned as-is so the caller refuses it with a
// receipt at the point of use; nothing here rejects a file at load.
func PagePermissionDecision(rules []seam.PagePermissionRule, origin, permission string) string {
	for _, r := range rules {
		if r.Origin == origin && r.Permission == permission {
			if state := PagePermissionNameState(permission); state != "active" {
				return state // never turn an ambiguous legacy key into authorization
			}
			return r.Decision
		}
	}
	return ""
}

func validatePagePermissionEdit(edit seam.PagePermissionEdit) error {
	parsed, err := url.Parse(edit.Origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("page permission origin %q must be scheme://host[:port] with no path", edit.Origin)
	}
	if PagePermissionNameState(edit.Permission) != "active" {
		return fmt.Errorf("page permission name %q is invalid or an ambiguous legacy application scheme; choose the exact scheme again", edit.Permission)
	}
	switch edit.Decision {
	case "", PagePermissionAllow, PagePermissionBlock:
		return nil
	}
	return fmt.Errorf("page permission decision %q must be allow, block, or empty to clear", edit.Decision)
}

// applyPagePermission sets, replaces or clears one rule. Origin is stored in
// the canonical lower-case scheme://host[:port] form CEF reports.
func applyPagePermission(c Config, edit seam.PagePermissionEdit) (Config, error) {
	// File input deliberately stays loadable even when malformed. An exact
	// existing stored row can always be removed, without normalizing its bytes
	// into a different row or validating it as permission to create a grant.
	if edit.Decision == "" {
		rules := make([]seam.PagePermissionRule, 0, len(c.PagePermissions))
		found := false
		for _, r := range c.PagePermissions {
			if r.Origin == edit.Origin && r.Permission == edit.Permission {
				found = true
				continue
			}
			rules = append(rules, r)
		}
		if found {
			c.PagePermissions = rules
			return c, nil
		}
	}
	edit.Origin = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(edit.Origin), "/"))
	if err := validatePagePermissionEdit(edit); err != nil {
		return Config{}, invalidPolicy(err.Error())
	}
	rules := make([]seam.PagePermissionRule, 0, len(c.PagePermissions)+1)
	for _, r := range c.PagePermissions {
		if r.Origin != edit.Origin || r.Permission != edit.Permission {
			rules = append(rules, r)
		}
	}
	if edit.Decision != "" {
		if len(rules) >= maxPagePermissions {
			return Config{}, invalidPolicy(fmt.Sprintf("at most %d stored page permissions are allowed", maxPagePermissions))
		}
		rules = append(rules, seam.PagePermissionRule{Origin: edit.Origin, Permission: edit.Permission, Decision: string(edit.Decision)})
	}
	c.PagePermissions = rules
	return c, nil
}

// applyPagePermissionsFile layers the file's rules over cfg without validating
// them: a bad rule is refused with a receipt when a page asks, so a hand-edited
// file can never stop Gormlin from booting.
func applyPagePermissionsFile(cfg *Config, from map[string]string, rules *[]seam.PagePermissionRule) error {
	if rules != nil {
		cfg.PagePermissions = clonePagePermissions(*rules)
		from["PagePermissions"] = "file"
	}
	return nil
}

func clonePagePermissions(rules []seam.PagePermissionRule) []seam.PagePermissionRule {
	if rules == nil {
		return nil
	}
	return append([]seam.PagePermissionRule{}, rules...)
}

// logPagePermissionApplied names the origin and permission a set or forget
// receipt changed; the origin is not a secret and no page content is logged.
func (a *Authority) logPagePermissionApplied(cmd seam.ConfigApplyCommand, receipt seam.ConfigApplyReceipt) {
	edit := cmd.Patch.PagePermission
	if edit == nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		return
	}
	action, decision := "forget", "cleared"
	if edit.Decision != "" {
		action, decision = "set", string(edit.Decision)
	}
	origin, permission := PagePermissionReceiptTarget(edit.Origin, edit.Permission)
	a.log.Info("page permission "+action, "receipt", true, "module", "config", "operation_id", cmd.CommandID,
		"origin", origin, "permission", permission, "decision", decision,
		"config_revision", *receipt.ResultingRevision, "cause", "operator_configuration_edit")
}
