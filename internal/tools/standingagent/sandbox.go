package standingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// sandboxSource stamps the security patch. It is not an operator source, so
// ApplyConfig raises the operator's Ask card for the exact changed row.
const sandboxSource = "agents-tool"

const sandboxSchema = `{"type":"object","properties":{
  "action":{"type":"string","enum":["sandbox_get","sandbox_set"]},
  "standing_agent_id":{"type":"string"},
  "sandbox_mode":{"type":"string","enum":["container","os","inherit"]},
  "sandbox_image":{"type":"string"}},
  "required":["action","standing_agent_id"],"additionalProperties":false}`

const sandboxDescription = "Read or change one active standing agent's sandbox. sandbox_get returns its explicit row, the effective sandbox and the settings revision. " +
	"sandbox_set takes sandbox_mode container (with sandbox_image), os (explicit OS sandbox) or inherit (remove the row; the \"*\" row or the OS default applies); os and inherit take no image. " +
	"Only Prime, in a Full-access turn attached to the local window, can change one, and the operator approves the exact row change on a card first. Nothing else in the security settings changes."

type sandboxRequest struct {
	Action          string        `json:"action"`
	StandingAgentID seam.OpaqueID `json:"standing_agent_id"`
	SandboxMode     string        `json:"sandbox_mode"`
	SandboxImage    string        `json:"sandbox_image"`
}

type sandboxReply struct {
	StandingAgentID seam.OpaqueID      `json:"standing_agent_id"`
	Explicit        *seam.AgentSandbox `json:"explicit"`
	Effective       seam.AgentSandbox  `json:"effective"`
	Revision        uint64             `json:"revision"`
}

// SandboxMember is agents sandbox_get and sandbox_set.
func SandboxMember(entries seam.StandingAgentEntries, authority *config.Authority) tools.Member {
	return tools.Member{Wait: []string{"sandbox_set"}, Handler: sandboxHandler(entries, authority),
		Def: tools.ToolDefinition{Name: "agent_sandbox", Description: sandboxDescription, InputSchema: json.RawMessage(sandboxSchema)}}
}

func sandboxHandler(entries seam.StandingAgentEntries, authority *config.Authority) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var p sandboxRequest
		if err := json.Unmarshal(call.Arguments, &p); err != nil || (p.Action != "sandbox_get" && p.Action != "sandbox_set") {
			return errorResult("agent_sandbox takes action sandbox_get or sandbox_set and standing_agent_id."), nil
		}
		if entries == nil || authority == nil {
			return errorResult("Agent sandbox settings are unavailable on this host."), nil
		}
		log := slog.Default().With("module", "agents", "receipt", true, "decision_point", "agent_sandbox", "action", p.Action,
			"standing_agent_id", p.StandingAgentID, "operation_id", tools.ExecutionContextFrom(ctx).OperationID)
		if p.Action == "sandbox_set" {
			return sandboxSet(ctx, entries, authority, p, log)
		}
		if err := activeTarget(ctx, entries, p.StandingAgentID); err != nil {
			log.Info("agent.sandbox_get refused", "outcome", "refused", "cause", err.Error())
			return errorResult(err.Error()), nil
		}
		security, revision := authority.Security()
		return tools.JSONResult(sandboxView(security, revision, p.StandingAgentID))
	}
}

// activeTarget is the exact roster check: a real, enabled, standing agent.
func activeTarget(ctx context.Context, entries seam.StandingAgentEntries, id seam.OpaqueID) error {
	if id == "" || id == "*" || strings.HasPrefix(string(id), "mcp:") {
		return fmt.Errorf("standing_agent_id %q cannot be targeted: it must name one standing agent.", id)
	}
	definition, err := entries.ReadStandingAgent(ctx, id)
	if err != nil {
		return fmt.Errorf("standing_agent_id %q could not be read: %w", id, err)
	}
	if definition == nil || !definition.Enabled || !definition.Standing {
		return fmt.Errorf("standing_agent_id %q is not on the active standing-agent roster.", id)
	}
	return nil
}

// primeFullLocal is why this call may not change a sandbox, or nil: it must be
// Prime's own Full-access turn, attached to the local window, not delegated.
func primeFullLocal(ctx context.Context) error {
	exec := tools.ExecutionContextFrom(ctx)
	if _, refusal := tools.PrimeMutationAuthority(ctx); refusal != "" {
		return fmt.Errorf("only an attached, non-delegated Prime turn can change a sandbox (%s)", refusal)
	}
	if exec.StandingAgentID != seam.StandingAgentID || tools.OriginFromContext(ctx).Kind != seam.WriterKindLocalGUI {
		return errors.New("only Prime, in a turn attached to the local window, can change a sandbox")
	}
	if exec.PermissionTier.Tier != seam.PermissionTierFull {
		return fmt.Errorf("a sandbox can be changed only in Full access; this turn is %s", exec.PermissionTier.Tier)
	}
	return nil
}

func sandboxSet(ctx context.Context, entries seam.StandingAgentEntries, authority *config.Authority, p sandboxRequest, log *slog.Logger) (tools.ToolResult, error) {
	refuse := func(cause string, err error) (tools.ToolResult, error) {
		log.Info("agent.sandbox_set refused", "outcome", "refused", "cause", cause, "detail", err.Error())
		return errorResult("The sandbox was not changed: " + err.Error()), nil
	}
	if err := primeFullLocal(ctx); err != nil {
		return refuse("not_authorized", err)
	}
	mode := seam.SandboxMode(p.SandboxMode)
	switch {
	case p.SandboxMode != "inherit" && mode != seam.SandboxOS && mode != seam.SandboxContainer:
		return refuse("invalid_mode", errors.New("sandbox_mode must be container, os or inherit"))
	case mode == seam.SandboxContainer && !validSandboxImage(p.SandboxImage):
		return refuse("invalid_image", errors.New("sandbox_image must be a container image with no leading dash and no whitespace"))
	case mode != seam.SandboxContainer && p.SandboxImage != "":
		return refuse("image_without_container", errors.New("only sandbox_mode container takes sandbox_image"))
	}
	id := p.StandingAgentID
	if err := activeTarget(ctx, entries, id); err != nil {
		return refuse("not_active_target", err)
	}
	before, _ := authority.Security()
	after := sandboxAfter(before, id, mode, p.SandboxImage)
	// The approval can wait on the operator: read the grant and the target again once it returns.
	ctx = config.WithSecurityRecheck(ctx, func(c context.Context) error {
		if err := primeFullLocal(c); err != nil {
			return err
		}
		if err := tools.CheckExecutionOperatorGrant(c); err != nil {
			return err
		}
		return activeTarget(c, entries, id)
	})
	command := seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: sandboxSource,
		Patch: seam.ConfigPatch{Security: &after, SecurityBase: &before}}
	log = log.With("command_id", command.CommandID, "sandbox_mode", p.SandboxMode)
	receipt, err := authority.ApplyConfig(ctx, command)
	if err != nil {
		log.Warn("agent.sandbox_set not applied", "outcome", "failed", "cause", err.Error())
		return errorResult("The sandbox was not changed: " + err.Error()), nil
	}
	if receipt.Outcome != "applied" {
		log.Info("agent.sandbox_set not applied", "outcome", receipt.Outcome, "error_code", receipt.ErrorCode, "cause", receipt.Message)
		return errorResult(fmt.Sprintf("The sandbox was not changed (%s): %s", receipt.Outcome, receipt.Message)), nil
	}
	now, revision := authority.Security()
	reply := sandboxView(now, revision, id)
	if !sameRow(explicitSandbox(after, id), reply.Explicit) {
		log.Warn("agent.sandbox_set unconfirmed", "outcome", "unconfirmed", "cause", "readback_mismatch", "revision", revision)
		return errorResult(fmt.Sprintf("The sandbox change was not confirmed by reading it back (settings revision %d).", revision)), nil
	}
	result, jsonErr := tools.JSONResult(reply)
	if len(receipt.ConsumerErrors) > 0 {
		result.IsError = true
		result.Content += "\nSaved, but a consumer of the settings failed: " + strings.Join(receipt.ConsumerErrors, "; ")
		log.Warn("agent.sandbox_set applied with consumer errors", "outcome", "applied_with_consumer_errors", "causes", receipt.ConsumerErrors)
		return result, jsonErr
	}
	log.Info("agent.sandbox_set applied", "outcome", "applied", "revision", revision, "effective_mode", reply.Effective.Mode)
	return result, jsonErr
}

// sandboxAfter is before with only id's row replaced (or removed for inherit).
func sandboxAfter(before seam.SecurityConfig, id seam.OpaqueID, mode seam.SandboxMode, image string) seam.SecurityConfig {
	after := before
	after.Sandboxes = nil
	for _, row := range before.Sandboxes {
		if row.Agent != string(id) {
			after.Sandboxes = append(after.Sandboxes, row)
		}
	}
	if mode != "" && mode != "inherit" {
		after.Sandboxes = append(after.Sandboxes, seam.AgentSandbox{Agent: string(id), Mode: mode, Image: image})
	}
	return after
}

func sandboxView(security seam.SecurityConfig, revision uint64, id seam.OpaqueID) sandboxReply {
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig { return security }}
	return sandboxReply{StandingAgentID: id, Explicit: explicitSandbox(security, id), Effective: confiner.Sandbox(string(id)), Revision: revision}
}

func explicitSandbox(security seam.SecurityConfig, id seam.OpaqueID) *seam.AgentSandbox {
	for _, row := range security.Sandboxes {
		if row.Agent == string(id) {
			found := row
			return &found
		}
	}
	return nil
}

func sameRow(a, b *seam.AgentSandbox) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// validSandboxImage refuses an empty image, a leading dash (a container command
// would read it as an option) and any whitespace or control character.
func validSandboxImage(image string) bool {
	return image != "" && !strings.HasPrefix(image, "-") &&
		strings.IndexFunc(image, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}
