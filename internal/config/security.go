package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bounds keep one operator's table readable in Admin and cheap to evaluate on
// every tool call.
const (
	maxSecurityRules   = 500
	maxSecurityAgents  = 200
	maxEgressAllowList = 200
)

var scopePrefixes = []string{"path:", "origin:", "mcp_server:", "palace_db:"}

// validateSecurity checks the whole security section. It is the one validator
// for every door into the section (Admin patch, stored snapshot), so a stored
// value can never be one the editor would refuse.
func validateSecurity(s seam.SecurityConfig) error {
	if len(s.Permissions) > maxSecurityRules {
		return fmt.Errorf("permissions: at most %d rules", maxSecurityRules)
	}
	seen := map[string]bool{}
	for i, rule := range s.Permissions {
		if err := ValidatePermissionRule(rule); err != nil {
			return fmt.Errorf("permissions[%d]: %w", i, err)
		}
		key := SecurityRuleKey(rule)
		if seen[key] {
			return fmt.Errorf("permissions[%d]: duplicate rule for %s", i, key)
		}
		seen[key] = true
	}
	if len(s.Sandboxes) > maxSecurityAgents || len(s.Egress) > maxSecurityAgents {
		return fmt.Errorf("sandboxes and egress: at most %d agents each", maxSecurityAgents)
	}
	agents := map[string]bool{}
	for i, box := range s.Sandboxes {
		if err := validateSandbox(box, agents); err != nil {
			return fmt.Errorf("sandboxes[%d]: %w", i, err)
		}
	}
	agents = map[string]bool{}
	for i, egress := range s.Egress {
		if err := validateEgress(egress, agents); err != nil {
			return fmt.Errorf("egress[%d]: %w", i, err)
		}
	}
	return nil
}

// SecurityRuleKey is a rule's identity: one rule per subject, agent and scope.
func SecurityRuleKey(rule seam.PermissionRule) string {
	return rule.Subject + " | " + rule.Agent + " | " + rule.Scope
}

func validToken(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && !strings.ContainsAny(value, "\t\r\n\x00")
}

// ValidatePermissionRule is the one rule validator, shared with the agent-ask
// path so a remembered "always allow" is a rule the editor would accept.
func ValidatePermissionRule(rule seam.PermissionRule) error {
	if !validToken(rule.Subject) || strings.Contains(rule.Subject, " ") {
		return fmt.Errorf("subject must be a tool family, family.action, mcp.remote.<server>.<tool> or *")
	}
	if !validToken(rule.Agent) || strings.Contains(rule.Agent, " ") {
		return fmt.Errorf("agent must be an agent id, a role name or *")
	}
	switch rule.Level {
	case seam.PermissionAsk, seam.PermissionAlwaysAllow, seam.PermissionDeny:
	case seam.PermissionAllowConversation:
		return fmt.Errorf("allow_conversation lasts until Gormlin stops and is never stored as a rule")
	default:
		return fmt.Errorf("level must be ask, always_allow or deny")
	}
	return validateScope(rule.Scope)
}

// validateScope accepts "*" or a prefixed value. A path may contain spaces;
// the other scope values are single tokens.
func validateScope(scope string) error {
	if scope == "*" {
		return nil
	}
	for _, prefix := range scopePrefixes {
		value, ok := strings.CutPrefix(scope, prefix)
		if !ok {
			continue
		}
		if !validToken(value) || (prefix != "path:" && strings.Contains(value, " ")) {
			return fmt.Errorf("scope %q has no valid value after %s", scope, prefix)
		}
		switch prefix {
		case "path:":
			if !filepath.IsAbs(value) {
				return fmt.Errorf("scope %q must name an absolute path", scope)
			}
		case "origin:":
			parsed, err := url.Parse(value)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Path != "" {
				return fmt.Errorf("scope %q must be scheme://host[:port] with no path", scope)
			}
		}
		return nil
	}
	return fmt.Errorf("scope %q must be *, path:<absolute path>, origin:<scheme://host[:port]>, mcp_server:<name> or palace_db:<name>", scope)
}

func validateSandbox(box seam.AgentSandbox, seen map[string]bool) error {
	if !validToken(box.Agent) || seen[box.Agent] {
		return fmt.Errorf("agent %q must be a unique agent id", box.Agent)
	}
	seen[box.Agent] = true
	switch box.Mode {
	case seam.SandboxOS:
		if box.Image != "" {
			return fmt.Errorf("an os sandbox takes no image")
		}
	case seam.SandboxContainer:
		if !validToken(box.Image) {
			return fmt.Errorf("a container sandbox needs the image you chose")
		}
	default:
		return fmt.Errorf("mode must be os or container")
	}
	return nil
}

func validateEgress(egress seam.AgentEgress, seen map[string]bool) error {
	if !validToken(egress.Agent) || seen[egress.Agent] {
		return fmt.Errorf("agent %q must be a unique agent id", egress.Agent)
	}
	seen[egress.Agent] = true
	switch egress.Mode {
	case seam.EgressDefault, seam.EgressDenyPrivate:
		if len(egress.Allow) > 0 {
			return fmt.Errorf("only an allowlist takes hosts")
		}
	case seam.EgressAllowlist:
		if len(egress.Allow) == 0 || len(egress.Allow) > maxEgressAllowList {
			return fmt.Errorf("an allowlist needs 1 to %d hosts", maxEgressAllowList)
		}
		for _, host := range egress.Allow {
			if !validToken(host) || strings.ContainsAny(host, "/ ") {
				return fmt.Errorf("allow host %q must be a bare host or host:port", host)
			}
		}
	default:
		return fmt.Errorf("mode must be default, deny_private or allowlist")
	}
	return nil
}

func cloneSecurity(s seam.SecurityConfig) seam.SecurityConfig {
	out := seam.SecurityConfig{
		Permissions: append([]seam.PermissionRule(nil), s.Permissions...),
		Sandboxes:   append([]seam.AgentSandbox(nil), s.Sandboxes...),
	}
	for _, egress := range s.Egress {
		egress.Allow = append([]string(nil), egress.Allow...)
		out.Egress = append(out.Egress, egress)
	}
	return out
}

// Security returns the stored security section and its revision. It is the
// cheap read the tool chokepoint makes on every call; callers must not modify
// the returned slices (a change replaces the whole section).
func (a *Authority) Security() (seam.SecurityConfig, uint64) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config.Security, a.revision
}
