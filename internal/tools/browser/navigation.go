package browser

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"log/slog"
)

// Navigation dispatches through the same host authority as toolbar commands.
// Its receipt explicitly does not equate command issuance with page completion.
type Navigation func(context.Context, string, string) seam.BrowserNavigationReceipt

func (f *Family) navigation(ctx context.Context, action, url string) (tools.ToolResult, error) {
	if f.Navigation == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "navigation authority unavailable", nil)
	}
	receipt := f.Navigation(ctx, action, url)
	slog.InfoContext(ctx, "browser navigation dispatch settled", "module", FamilyModule,
		"receipt", true, "operation_id", receipt.OperationID, "action", action,
		"outcome", receipt.Outcome, "completion", receipt.Completion)
	result, err := tools.JSONResult(receipt)
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome == "rejected"
	// The receipt's observed_state carries the page title and URL, which the
	// page controls.
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}
