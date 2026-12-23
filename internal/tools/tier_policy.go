package tools

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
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
	// ProgramDir and HostPrograms are credentialpaths.Sources' fields: they
	// decide which project folders are never written.
	ProgramDir   string
	HostPrograms func() []credentialpaths.HostProgram
}

func (p TierPolicy) Decide(ctx context.Context, origin Origin, family, action string, resource Resource) Decision {
	resolved := origin.PermissionTier
	origin.delegationBound = hasAcceptedDelegation(ExecutionContextFrom(ctx), resolved.Tier)
	class := ActionClass(family, action)
	// Only the envelope changes class. RunNested still admits each step.
	if family == "browser" && action == "batch" && resource.Kind == "read_batch" {
		class = ActionRead
	}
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
	if resolved.Tier == seam.PermissionTierProject && class == ActionWorkspaceWrite {
		verdict, sourceClass, destinationClass, refused := p.projectWriteCredentialRefusal(ctx, origin, family, action, resource)
		if refused {
			decision = Decision{Reason: verdict.RefusalReason(), Code: CodeToolTierDenied}
			readAttrs = append(verdict.Attrs(), "source_path_class", sourceClass,
				"destination_path_class", destinationClass, "action", action)
		} else if sourceClass == ReadPathGitMetadata || destinationClass == ReadPathGitMetadata {
			decision = Decision{Reason: writeTargetProtected, Code: CodeToolTierDenied}
			readAttrs = append(readAttrs, "read_path_class", ReadPathGitMetadata, "source_path_class", sourceClass,
				"destination_path_class", destinationClass, "action", action)
		}
	}
	if decision.Allow && resolved.Tier == seam.PermissionTierProject && class == ActionWorkspaceWrite {
		if why := p.projectReadOnly(origin.WorkspaceRoots); why != nil {
			decision = Decision{Reason: why.Message, Code: CodeToolTierDenied}
			readAttrs = append(readAttrs, "project_read_only", why.Class)
		}
	}
	if decision.Allow {
		if target, ok, parseErr := projectReadTarget(resolved.Tier, family, class, resource); parseErr != nil {
			verdict := ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: parseErr.Error(),
				Reason: readRefusalPrefix + "the file URL could not be parsed to a local path"}
			decision = Decision{Reason: verdict.RefusalReason(), Code: CodeToolTierDenied}
			readAttrs = verdict.Attrs()
		} else if ok {
			boundary, _ := ctx.Value(tierReadBoundaryKey{}).(*ReadBoundary)
			if boundary == nil {
				boundary = p.projectReadBoundary(ctx, origin, family)
			}
			verdict := boundary.decisionVerdict(target)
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
func projectReadTarget(tier seam.PermissionTier, family string, class ActionClassName, resource Resource) (string, bool, error) {
	if tier != seam.PermissionTierProject {
		return "", false, nil
	}
	if family == "fs" && class == ActionRead && resource.Kind == "path" {
		return resource.Primary, true, nil
	}
	if family == "browser" && resource.Kind == "url" {
		return FileURLPath(resource.Primary)
	}
	return "", false, nil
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
		case family == "browser" && action == "batch" && resource.Kind == "batch":
			reason = "browser batch stopped before running: " + resource.Primary + " needs project or full; plan allows only reads."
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
