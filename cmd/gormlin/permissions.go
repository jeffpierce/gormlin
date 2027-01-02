package main

// permissions.go — composition of the operator's permission authority
// (internal/toolperm): the Ask card rides the ask_user service and its bridge
// route, "Always allow" is stored through the config authority, remote MCP
// tools are classified from contracts/catalog/mcp-remote-reviewed.v1.json, and a security
// edit from anything but the operator's own surfaces raises an Ask card first.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/mcpcatalog"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/permissionask"
)

// mcpReviewTable loads the reviewed-descriptor contract once. A malformed
// contract is a startup fault, never an empty table.
var mcpReviewTable = sync.OnceValues(func() (*mcpcatalog.Review, error) {
	return mcpcatalog.LoadReview(catalog.MCPRemoteReviewed)
})

// mcpToolRisk is the registry's classification of a remote MCP call: the
// reviewed row's risk, or unreviewed when no row names the exact tool.
func mcpToolRisk(review *mcpcatalog.Review) tools.MCPRisk {
	return func(server, tool string) toolperm.Risk {
		row, ok := review.Lookup(server, tool)
		if !ok {
			return toolperm.RiskUnreviewed
		}
		return toolperm.Risk(row.Risk)
	}
}

// wireNormalPermissions installs the permission authority on the window's tool
// registry and bridge deps, and gives computer_use the probe of open operator
// prompts it refuses input during. It runs after the Deps literal exists.
func (w *windowStartup) wireNormalPermissions(d windowDeps, normal *windowNormal, questions *askuser.Service, browser *browserWiring) error {
	w.computer.SetPromptProbe(operatorPromptProbe(questions, browser))
	if browser != nil {
		w.computer.SetSecureProbe(browser.anySecureTab)
		w.harnessSecure.Set(browser.harnessCaptureState)
	} else {
		w.harnessSecure.Set(func() harnessCaptureState { return harnessCaptureState{} }) // no browser: no secure tab can exist
	}
	perms, err := composePermissions(w.registry, d.configAuthority, questions, w.log)
	if err != nil {
		return fmt.Errorf("compose tool permissions: %w", err)
	}
	normal.deps.Permissions = perms
	if normal.mcpClients != nil {
		normal.mcpClients.manager.SetSamplingConsent(perms)
	}
	normal.deps.Containers = newContainerRuntimeBridge(w.log)
	normal.deps.DefaultBrowser = newDefaultBrowserBridge(d.homes.Settings, w.log)
	review, err := mcpReviewTable()
	if err != nil {
		return fmt.Errorf("face permissions: %w", err)
	}
	normal.installFacePermissions(d, perms, mcpToolRisk(review))
	return nil
}

func composePermissions(registry *tools.Registry, authority *config.Authority, questions *askuser.Service, log *slog.Logger) (*toolperm.Authority, error) {
	review, err := mcpReviewTable()
	if err != nil {
		return nil, err
	}
	perms, err := toolperm.New(toolperm.Deps{Security: authority.Security, FollowRuleLinks: authority.FollowRuleLinks, Questions: questions, Config: authority, Log: log})
	if err != nil {
		return nil, err
	}
	registry.SetPermissions(perms, mcpToolRisk(review))
	registry.RegisterOperatorWait(permissionask.Definition(), permissionask.Handler(perms))
	authority.SetSecurityEditGuard(securityEditCard(questions))
	log.Info("tool permissions ready", "module", string(seam.ModuleTools), "receipt", true, "mcp_reviewed_rows", review.Len())
	return perms, nil
}

// securityEditCard asks the operator to approve a security change that did not
// come from Admin. It must run inside an operator-wait tool (the settings tool
// that carries the change registers with RegisterOperatorWait, like ask_user):
// the turn is already parked, so waiting here cannot stall other tool calls.
//
// The card is an exact approval, not an ordinary question: WaitExact binds the
// answer to this summary's digest, refuses a replay or a changed request under
// the same tool identity, and never appears on the LAN viewer. An ordinary Wait
// reuses whatever answer that key already holds, so a second security proposal
// in one tool call could ride the approval given for the first one. Every
// outcome is logged by Authority.guardSecurityEdit (security_guard.go) with the
// error returned here as its cause, so this guard adds no receipt of its own.
func securityEditCard(questions *askuser.Service) config.SecurityEditGuard {
	return func(ctx context.Context, summary string) error {
		execution := tools.ExecutionContextFrom(ctx)
		if execution.AcceptedOrigin == nil || execution.OperationID == "" || execution.ToolCallID == "" {
			return errors.New("no operator conversation to ask")
		}
		identity := askuser.Identity{ConversationID: execution.AcceptedOrigin.ConversationID,
			OperationID: execution.OperationID, ToolCallID: execution.ToolCallID + "#security"}
		reply, err := questions.WaitExact(ctx, identity, "Approve this security settings change?", summary)
		if err != nil {
			return err
		}
		if reply.Outcome != askuser.OutcomeSelected || len(reply.Selected) != 1 || reply.Selected[0] != 0 {
			return fmt.Errorf("the operator did not allow it (%s)", reply.Outcome)
		}
		return nil
	}
}
