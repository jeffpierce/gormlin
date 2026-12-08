package tools

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type tierReadBoundaryKey struct{}

const CodeToolTierDenied = "ERR-TOOL-TIER-DENIED"

// subagentTierPending is the ordinary refusal when a caller has no durable
// parent authority with which to constrain new work.
const subagentTierPending = "This task has no saved operator permissions for a helper. Start it again before handing off work."

// TierPolicy is the single host admission policy. Its MCP reader resolves the
// configured server flag at decision time so live config edits take effect.
type TierPolicy struct {
	// MCPServerReadOnly reports one MCP server's read_only flag from the live
	// configuration. The turn's accepted revision is not kept once an edit
	// replaces it, so the flag is never read from that revision.
	MCPServerReadOnly func(server string) bool
	// ComputerUseHolders returns the live configured holder list. computer_use
	// is refused for every agent outside it, at every tier.
	ComputerUseHolders func() []string
	// MCPToolRead reports a remote tool whose reviewed descriptor row says read
	// (contracts/catalog/mcp-remote-reviewed.v1.json); such a call is a read.
	MCPToolRead func(server, tool string) bool
	// SecurityRules returns the operator's live permission rules. At the
	// Project tier a rule with a path scope that does not deny a read adds that
	// folder to where the agent may read (toolperm.AddedFolders).
	SecurityRules func() []seam.PermissionRule
	// DataRoot is Gormlin's configured data root, never read at the Project
	// tier. The platform default data root is refused as well.
	DataRoot string
	// CodexHome and ClaudeCredentialsPath are the configured model sign-ins;
	// their owners add the default places, all refused at the Project tier.
	CodexHome             string
	ClaudeCredentialsPath string
	// EnrolledCredentialFiles lists the file locators of every enabled source
	// the credential authority holds, without reading them; each is refused
	// at the Project tier. nil: no authority is wired.
	EnrolledCredentialFiles func() ([]string, error)
}

func (p TierPolicy) Decide(ctx context.Context, origin Origin, family, action string, resource Resource) Decision {
	resolved := origin.PermissionTier
	origin.delegationBound = hasAcceptedDelegation(ExecutionContextFrom(ctx), resolved.Tier)
	class := ActionClass(family, action)
	if !resolved.Tier.Valid() {
		decision := Decision{Reason: missingTierReason(resolved.Tier), Code: CodeToolTierDenied}
		logToolTierDecision(ctx, origin, resolved, family, action, class, resource, decision)
		return decision
	}
	// Full admits every class, so the read-only lookup (a live configuration
	// read) runs only where its answer can change the decision.
	if resolved.Tier != seam.PermissionTierFull && family == "mcp" && action == "call" {
		if p.MCPServerReadOnly != nil && p.MCPServerReadOnly(resource.Secondary) ||
			p.MCPToolRead != nil && p.MCPToolRead(resource.Secondary, resource.Primary) {
			class = ActionRead
		}
	}
	// log_completed / log_suggested / log_verdict only write text onto the calling worker's own
	// task (the dag handler also refuses any caller that is not that worker), so
	// every tier admits them from a DAG work origin; anyone else stays external.
	if family == "dag" && (action == "log_completed" || action == "log_suggested" || action == "log_verdict") {
		if accepted := ExecutionContextFrom(ctx).AcceptedOrigin; accepted != nil && accepted.Kind == "work" && accepted.Work != nil {
			class = ActionRead
		}
	}
	decision, holderOK := Decision{}, true
	// Full access blocks nothing (project lead, 2026-11-10), so the holder list only
	// narrows computer_use at the lower tiers.
	if family == ComputerUseFamily && resolved.Tier != seam.PermissionTierFull {
		decision, holderOK = p.computerUseHolderDecision(string(ExecutionContextFrom(ctx).StandingAgentID))
	}
	if holderOK {
		decision = tierDecision(resolved.Tier, origin, family, action, class, resource)
	}
	var readAttrs []any
	if decision.Allow {
		if target, ok := projectReadTarget(resolved.Tier, family, class, resource); ok {
			boundary, _ := ctx.Value(tierReadBoundaryKey{}).(*ReadBoundary)
			if boundary == nil {
				boundary = p.projectReadBoundary(ctx, origin, family)
			}
			verdict := boundary.Check(target)
			readAttrs = verdict.Attrs()
			if !verdict.Allowed {
				decision = Decision{Reason: verdict.RefusalReason()}
				// Keep the decisional cause and path class without copying the target into the receipt.
				resource.Primary, resource.Secondary = "", ""
			}
		}
	}
	if !decision.Allow {
		decision.Code = CodeToolTierDenied
	}
	logToolTierDecision(ctx, origin, resolved, family, action, class, resource, decision, readAttrs...)
	return decision
}

// projectReadTarget names the local path a Project-tier call reads, if any:
// an fs read action's path or folder, or a browser page opened from a file:
// URL. Plan and Full are untouched.
func projectReadTarget(tier seam.PermissionTier, family string, class ActionClassName, resource Resource) (string, bool) {
	if tier != seam.PermissionTierProject {
		return "", false
	}
	if family == "fs" && class == ActionRead && resource.Kind == "path" {
		return resource.Primary, true
	}
	if family == "browser" && resource.Kind == "url" {
		return FileURLPath(resource.Primary)
	}
	return "", false
}

// missingTierReason names the execution-context field a tool call lacked.
func missingTierReason(tier seam.PermissionTier) string {
	if tier == "" {
		return "execution context field PermissionTier.Tier is missing; the tool call is refused"
	}
	return "execution context field PermissionTier.Tier is invalid (" + string(tier) + "); the tool call is refused"
}

func tierDecision(tier seam.PermissionTier, origin Origin, family, action string, class ActionClassName, resource Resource) Decision {
	allow := false
	reason := "action is not admitted by this permission tier"
	switch tier {
	case seam.PermissionTierFull:
		allow, reason = true, "full tier allows all host tool actions"
	case seam.PermissionTierPlan:
		switch {
		case family == "spawn_agent" && action == "spawn":
			if origin.delegationBound {
				allow, reason = true, "helper inherits the accepted permission ceiling"
			} else {
				reason = subagentTierPending
			}
		case class == ActionRead:
			allow, reason = true, "plan tier allows read actions"
		}
	case seam.PermissionTierProject:
		switch {
		case class == ActionRead:
			allow, reason = true, "project tier allows read actions"
		case class == ActionWorkspaceWrite:
			allow, reason = projectWriteAllowed(origin.WorkspaceRoots, resource)
		case family == "computer_use":
			reason = "project tier does not allow computer_use"
		case family == "mcp" && (action == "add" || action == "update" || action == "remove"):
			// A saved stdio server runs any command on the host, past project exec's workspace limit.
			reason = "project tier does not allow adding, changing or removing MCP servers"
		case family == "exec":
			allow, reason = projectExecAllowed(origin.WorkspaceRoots, resource)
		case family == "spawn_agent" && action == "spawn":
			if origin.delegationBound {
				allow, reason = true, "helper inherits the accepted permission ceiling"
			} else {
				reason = subagentTierPending
			}
		case family == "dag" && action == "spec_submit":
			if origin.delegationBound {
				allow, reason = true, "DAG workers inherit the accepted Project ceiling"
			} else {
				reason = subagentTierPending
			}
		default:
			allow, reason = true, "project tier allows this external action"
		}
	}
	if allow {
		return Decision{Allow: true, Reason: reason}
	}
	return Decision{Reason: reason}
}

func projectWriteAllowed(roots []string, resource Resource) (bool, string) {
	paths := []string{resource.Primary}
	if resource.Secondary != "" {
		paths = append(paths, resource.Secondary)
	}
	for _, raw := range paths {
		path, err := resolveResourcePath(raw, roots)
		if err != nil || !withinAnyRoot(path, roots) {
			return false, "workspace write target is outside this conversation's workspace"
		}
		if protectedPath(path) {
			return false, "workspace write target is protected"
		}
	}
	return true, "workspace write is inside this conversation's workspace"
}

func projectExecAllowed(roots []string, resource Resource) (bool, string) {
	cwd := resource.Secondary
	if cwd == "" && len(roots) > 0 {
		cwd = roots[0]
	}
	path, err := resolveResourcePath(cwd, roots)
	if err == nil && withinAnyRoot(path, roots) {
		return true, "exec cwd is inside this conversation's workspace"
	}
	return false, "project tier requires exec cwd inside this conversation's workspace"
}

func resolveResourcePath(raw string, roots []string) (string, error) {
	if raw == "" {
		if len(roots) == 0 {
			return "", os.ErrNotExist
		}
		raw = roots[0]
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, strings.TrimLeft(strings.TrimPrefix(raw, "~"), `/\`))
	}
	if !filepath.IsAbs(raw) {
		if len(roots) == 0 {
			return "", os.ErrNotExist
		}
		raw = filepath.Join(roots[0], raw)
	}
	return resolveWithExistingAncestor(raw)
}

// resolveWithExistingAncestor resolves raw the one way every path decision
// shares (pathid): links and Windows junctions followed, a missing tail kept.
func resolveWithExistingAncestor(raw string) (string, error) {
	return pathid.ResolveLenient(raw)
}

func withinAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		resolvedRoot, err := resolveWithExistingAncestor(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(resolvedRoot, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func protectedPath(path string) bool {
	home, _ := os.UserHomeDir()
	protected := []string{}
	if home != "" {
		protected = append(protected,
			filepath.Join(home, ".ssh"), filepath.Join(home, ".gormlin"), filepath.Join(home, ".aws"),
			filepath.Join(home, ".azure"), filepath.Join(home, ".gnupg"), filepath.Join(home, ".kube"), filepath.Join(home, ".docker"),
			filepath.Join(home, ".config", "gcloud"), filepath.Join(home, ".config", "gnome-keyring"),
			filepath.Join(home, ".local", "share", "keyrings"), filepath.Join(home, ".password-store"),
			filepath.Join(home, "Library", "Keychains"), filepath.Join(home, "AppData", "Roaming", "Microsoft", "Credentials"),
			filepath.Join(home, "AppData", "Local", "Microsoft", "Credentials"), filepath.Join(home, "AppData", "Local", "Microsoft", "Vault"))
	}
	for _, variable := range []string{"APPDATA", "LOCALAPPDATA"} {
		if base := os.Getenv(variable); base != "" {
			protected = append(protected, filepath.Join(base, "Microsoft", "Credentials"),
				filepath.Join(base, "Microsoft", "Vault"), filepath.Join(base, "Microsoft", "Protect"))
		}
	}
	for _, root := range protected {
		resolved, err := resolveWithExistingAncestor(root)
		if err == nil && pathWithin(path, resolved) {
			return true
		}
	}
	for current := path; current != filepath.Dir(current); current = filepath.Dir(current) {
		if strings.EqualFold(filepath.Base(current), ".git") {
			return true
		}
	}
	return false
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func boundedResource(resource Resource) Resource {
	resource.Primary = boundedTarget(resource.Primary)
	resource.Secondary = boundedTarget(resource.Secondary)
	return resource
}

func boundedTarget(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := url.Parse(value); err == nil && parsed.Scheme != "" {
		if parsed.Host != "" {
			value = parsed.Scheme + "://" + parsed.Host
		} else {
			value = parsed.Scheme + ":<target>"
		}
	}
	if len(value) > 240 {
		value = value[:240] + "…"
	}
	return value
}
