package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func admissionPair(call ToolCall) (string, string, map[string]any) {
	var args map[string]any
	_ = json.Unmarshal(call.Arguments, &args)
	if args == nil {
		args = map[string]any{}
	}
	if call.Name == "palace" {
		area := stringValue(args, "area")
		var nested map[string]any
		if raw, ok := args["request"].(map[string]any); ok {
			nested = raw
		} else if encoded, err := json.Marshal(args["request"]); err == nil {
			_ = json.Unmarshal(encoded, &nested)
		}
		if nested != nil {
			return "palace_" + area, stringValue(nested, "action"), nested
		}
		return "palace_" + area, "invoke", args
	}
	action, ok := implicitToolActions[call.Name]
	if ok {
		return call.Name, action, args
	}
	if action = stringValue(args, "action"); action == "" {
		action = "invoke"
	}
	return call.Name, action, args
}

func admissionResource(family, action string, args map[string]any, roots []string) Resource {
	if strings.HasPrefix(family, "palace_") {
		return Resource{Kind: "database", Primary: stringValue(args, "database")}
	}
	switch family {
	case "fs":
		resource := Resource{Kind: "path", Primary: stringValue(args, "path")}
		if action == "move" {
			resource.Primary, resource.Secondary = stringValue(args, "source"), stringValue(args, "destination")
		} else if resource.Primary == "" {
			resource.Primary = stringValue(args, "directory")
		}
		return resource
	case "exec":
		return Resource{Kind: "process", Primary: "command", Secondary: strings.TrimSpace(stringValue(args, "workdir"))}
	case "browser":
		if action == "batch" {
			steps, _ := args["actions"].([]any)
			for i, raw := range steps {
				step, _ := raw.(map[string]any)
				name := stringValue(step, "action")
				if ActionClass(family, name) != ActionRead {
					// Only log a registered action, never arbitrary input.
					if _, known := actionClassTable[ActionKey{family, name}]; !known {
						name = "unknown"
					}
					return Resource{Kind: "batch", Primary: fmt.Sprintf("actions[%d] (%s)", i, name)}
				}
			}
			if len(steps) > 0 {
				return Resource{Kind: "read_batch"}
			}
		}
		if strings.HasPrefix(action, "webmcp_") {
			return Resource{Kind: "webmcp", Primary: stringValue(args, "tool")}
		}
		if action == "click_selector" || action == "type_into_selector" || action == "measure_contrast" {
			return Resource{Kind: "target", Primary: "selector"}
		}
		return Resource{Kind: "url", Primary: stringValue(args, "url")}
	case "mcp":
		return Resource{Kind: "mcp", Primary: stringValue(args, "tool"), Secondary: firstNonEmpty(stringValue(args, "server"), stringValue(args, "server_name"))}
	case "spawn_agent":
		return Resource{Kind: "subagent", Primary: stringValue(args, "standing_agent_id"), Secondary: stringValue(args, "permission_tier")}
	case "computer_use":
		return Resource{Kind: "target", Primary: firstNonEmpty(stringValue(args, "window_id"), stringValue(args, "element_id"))}
	case "dag":
		return Resource{Kind: "dag", Primary: stringValue(args, "run_id")}
	}
	for _, field := range []string{"path", "directory", "url", "target", "process", "run_id"} {
		if value := stringValue(args, field); value != "" {
			kind := field
			if field == "directory" {
				kind = "path"
			}
			return Resource{Kind: kind, Primary: value}
		}
	}
	if len(roots) > 0 && action == "run" {
		return Resource{Kind: "process", Secondary: roots[0]}
	}
	return Resource{Kind: "target"}
}

// logToolTierDecision records one tier decision on the call's unit event
// (tool_unit.go) as fields. Decide can also run outside a tool call (a tool
// face's pre-check, a native approval probe); with no unit in ctx the
// decision is written as an ordinary INFO line instead, so it is never lost.
func logToolTierDecision(ctx context.Context, origin Origin, tier seam.ResolvedPermissionTier, family, action string, class ActionClassName, resource Resource, decision Decision, extra ...any) {
	resource = boundedResource(resource)
	attrs := []any{"tier", string(tier.Tier), "tier_source", string(tier.Source), "tier_config_revision", tier.ConfigRevision.String(),
		"conversation_id", origin.ConversationID, "origin_kind", string(origin.Kind), "origin_id", origin.ID,
		"tier_family", family, "tier_action", action,
		"class", string(class), "resource_kind", resource.Kind, "resource", resource.Primary,
		"resource_secondary", resource.Secondary, "tier_allow", decision.Allow,
		"tier_reason", decision.Reason, "tier_error_code", decision.Code}
	attrs = append(attrs, extra...)
	if unit := diag.UnitFrom(ctx); unit != nil {
		for i := 0; i+1 < len(attrs); i += 2 {
			if value, isString := attrs[i+1].(string); !isString || value != "" {
				unit.Set(attrs[i].(string), attrs[i+1])
			}
		}
		return
	}
	slog.InfoContext(ctx, "tool tier decision", append([]any{"module", "tools",
		"operation_id", origin.OperationID, "tool_call_id", origin.ToolCallID}, attrs...)...)
}

func tierRefusalSentence(origin Origin, tier seam.ResolvedPermissionTier, family, action string, class ActionClassName, reason string) string {
	if family == "browser" && action == "batch" && strings.HasPrefix(reason, "browser batch stopped") {
		return reason
	}
	if strings.HasPrefix(reason, "workspace write target could not be resolved") {
		return family + " " + action + " is refused: " + reason + ". The path (or a link or junction on it) could not be followed, so the write was refused."
	}
	if family == ComputerUseFamily && strings.HasPrefix(reason, computerUseHolderPrefix) {
		return reason + "."
	}
	required := requiredTierOptions(tier.Tier, family, action, class, reason)
	if origin.Kind == seam.FaceOriginKind {
		// There is no Admin selector for the default tier yet, so
		// name the setting that really exists: the watched settings file key.
		return fmt.Sprintf("tool face %q refused %s %s: Gormlin's permission mode is %s, which %s; %s needs %s. The operator chooses the mode with default_permission_tier in Gormlin's settings file (gormlin.json).",
			origin.ID, family, action, tier.Tier, permissionModeDescription(tier.Tier), action, required)
	}
	if class == ActionWorkspaceWrite && tier.Tier == seam.PermissionTierPlan {
		return family + " " + action + " needs the project tier; this conversation is in " + string(tier.Tier) + ". Ask the operator to change the tier."
	}
	if strings.HasPrefix(reason, credentialpaths.ReadOnlyPrefix) {
		return family + " " + action + " is refused: " + reason
	}
	if strings.HasPrefix(reason, readRefusalPrefix) {
		return family + " " + action + " is refused: " + reason + ". " + readRefusalAdvice(family, reason)
	}
	if reason == writeTargetOutside || reason == writeTargetProtected || strings.HasPrefix(reason, "project tier requires exec cwd") {
		return family + " " + action + " is refused: " + reason + ". Choose a permitted workspace target or ask the operator to change the tier."
	}
	if reason == subagentTierPending {
		return family + " " + action + " is refused: " + reason + ". Ask the operator to configure a permitted child tier."
	}
	return family + " " + action + " needs " + required + "; this conversation is in " + string(tier.Tier) + ". Ask the operator to change the tier."
}

// refusedWriteTarget names the path a workspace write was refused for, and why
// a protected one is.
func refusedWriteTarget(reason string, resource Resource) string {
	why := ""
	switch reason {
	case writeTargetProtected:
		why = " Project mode reads .git but never writes in it."
	case writeTargetOutside:
	default:
		return ""
	}
	target := quoted(resource.Primary)
	if resource.Secondary != "" {
		target += " or " + quoted(resource.Secondary)
	}
	return " The refused target is " + target + "." + why
}

func requiredTierOptions(tier seam.PermissionTier, family, action string, class ActionClassName, reason string) string {
	if family == "computer_use" || family == "spawn_agent" && action == "spawn" || family == "dag" && action == "spec_submit" {
		return "full"
	}
	if tier == seam.PermissionTierProject && (strings.Contains(reason, "outside this conversation's workspace") ||
		strings.Contains(reason, "workspace write target is protected") || strings.HasPrefix(reason, "project tier requires exec cwd") ||
		reason == subagentTierPending) {
		return "full"
	}
	switch class {
	case ActionRead:
		return "plan"
	case ActionWorkspaceWrite, ActionExternal:
		return "project or full"
	default:
		return "full"
	}
}

func permissionModeDescription(tier seam.PermissionTier) string {
	switch tier {
	case seam.PermissionTierPlan:
		return "allows reads only"
	case seam.PermissionTierProject:
		return "allows reads, workspace writes, and external actions"
	case seam.PermissionTierFull:
		return "allows all tool actions"
	default:
		return "is unavailable"
	}
}

func stringValue(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// readRefusalAdvice says what the operator can do about a Project-tier read
// refusal. A credential location has no fix below Full access.
func readRefusalAdvice(family, reason string) string {
	if strings.Contains(reason, hardLinkUnprovenWords) {
		return "Ask the operator to put a separate copy of the file in the project folder, or to change the tier to full access."
	}
	if strings.Contains(reason, readReplacedWords) {
		return "Try again; if it happens again, another program is changing that place."
	}
	if strings.HasSuffix(reason, readRuledOutWords) {
		return "Ask the operator to change the rule if you need it."
	}
	if strings.HasPrefix(reason, readRefusalPrefix+"no credential locations") {
		return "Credential locations are never read in project mode; only full access reads them."
	}
	rule := "Always allow or Ask first"
	if family == "browser" {
		rule = "Always allow" // a page cannot raise the operator's Ask
	}
	return "Read inside the project folder, or ask the operator to add the folder with a path: permission rule (" + rule + ") or to change the tier."
}
