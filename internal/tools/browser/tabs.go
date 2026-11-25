package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// TabCreationReceipt reports host tab registration and native issuance. It does
// not associate the new tab with a completed document or HTTP request. The
// operation, tool call and configuration ids are for the log; the agent sees
// what happened.
type TabCreationReceipt struct {
	OperationID       seam.OpaqueID       `json:"-"`
	ParentOperationID seam.OpaqueID       `json:"-"`
	ToolCallID        string              `json:"-"`
	ConfigRevision    seam.ConfigRevision `json:"-"`
	Action            string              `json:"action"`
	RequestedURL      string              `json:"requested_url"`
	TargetID          string              `json:"target_id"`
	Generation        uint64              `json:"generation"`
	TabID             string              `json:"tab_id,omitempty"`
	ActiveTabID       string              `json:"active_tab_id,omitempty"`
	NativeHandle      int                 `json:"native_handle,omitempty"`
	Outcome           string              `json:"outcome"`
	Completion        string              `json:"completion"`
	Association       string              `json:"association"`
	ErrorCode         string              `json:"error_code,omitempty"`
	Error             string              `json:"error,omitempty"`
}

type NewTab func(context.Context, string) TabCreationReceipt

func newTabURL(params map[string]any) (string, error) {
	value, exists := params["url"]
	if !exists {
		return "about:blank", nil
	}
	url, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("url must be a string when supplied")
	}
	if strings.TrimSpace(url) == "" {
		return "about:blank", nil
	}
	return url, nil
}

func (f *Family) newTab(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	url, err := newTabURL(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "new_tab", err.Error(), err)
	}
	if f.NewTab == nil {
		return tools.ToolResult{}, newError(CodeUnknown, "new_tab", "tab owner is unavailable", nil)
	}
	receipt := f.NewTab(ctx, url)
	slog.InfoContext(ctx, "browser new tab settled", "module", FamilyModule, "receipt", true,
		"operation_id", receipt.OperationID, "parent_operation_id", receipt.ParentOperationID,
		"tool_call_id", receipt.ToolCallID, "config_revision", receipt.ConfigRevision,
		"tab_id", receipt.TabID, "outcome", receipt.Outcome, "error_code", receipt.ErrorCode)
	result, err := tools.JSONResult(receipt)
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome != "issued"
	return frameToolResult(ctx, NewWebContentSecurity("browser.new_tab"), result)
}
