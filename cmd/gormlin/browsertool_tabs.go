package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func (b *browserWiring) newToolTab(ctx context.Context, url string) browsertools.TabCreationReceipt {
	execution := tools.ExecutionContextFrom(ctx)
	r := browsertools.TabCreationReceipt{
		OperationID: seam.NewOpaqueID(), ParentOperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, ConfigRevision: execution.ConfigRevision,
		Action: "new_tab", RequestedURL: url, Outcome: "effect_interrupted",
		Completion: "not_confirmed", Association: "not_correlated",
	}
	var tabID string
	var err error
	if url != "" {
		if egressErr := b.checkAgentDestination(ctx, url); egressErr != nil {
			err = egressErr
			r.ErrorCode = egressErrorCode(egressErr)
		}
	}
	if err == nil {
		tabID, err = b.createTab(ctx, b.newTabURL(url, "agent_tool", false), false)
	}
	b.mu.Lock()
	r.TargetID, r.Generation, r.ActiveTabID = b.targetID, b.generation, b.activeTabID
	if err == nil {
		r.TabID, r.Outcome = tabID, "issued"
		for handle, tab := range b.tabs {
			if tab.ID == tabID {
				r.NativeHandle = int(handle)
				break
			}
		}
	}
	b.mu.Unlock()
	if err != nil {
		if r.ErrorCode == "" {
			r.ErrorCode = "tab_create_failed"
		}
		r.Error = err.Error()
	}
	b.log.Info("browser tool tab creation", "module", "browser", "receipt", true,
		"operation_id", r.OperationID, "parent_operation_id", r.ParentOperationID,
		"tool_call_id", r.ToolCallID, "config_revision", r.ConfigRevision,
		"target_id", r.TargetID, "generation", r.Generation, "tab_id", r.TabID,
		"native_handle", r.NativeHandle, "requested_url", shell.RedactNavigationURL(url),
		"outcome", r.Outcome, "completion", r.Completion, "association", r.Association,
		"error_code", r.ErrorCode, "cause", err)
	return r
}
