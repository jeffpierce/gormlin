package webmcp

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// list reports the active tab's registered tools.
func (f *Family) list(ctx context.Context) (tools.ToolResult, error) {
	res, err := f.Host.List(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameResult(ctx, "webmcp.list", res, false)
}

// guardPage decides the page before anything of it is read. Without the
// browser's own check no page can be shown to be allowed.
func (f *Family) guardPage(ctx context.Context, action string) (func(url string) error, error) {
	if f.GuardPage != nil {
		return f.GuardPage(ctx, "webmcp_"+action, action == "call")
	}
	if tools.ReadBoundaryFrom(ctx) != nil || tools.HasLocalReadRules(ctx) {
		return nil, &Error{Code: CodeDenied, Action: action, Message: "the browser cannot check this tab against folder rules"}
	}
	return func(string) error { return nil }, nil
}

// sites searches the Palace discovery index. A local page the agent may not
// read is left out and counted.
func (f *Family) sites(ctx context.Context, callID string, args arguments) (tools.ToolResult, error) {
	res, err := f.Host.Sites(ctx, args.Query, args.Limit)
	if err != nil {
		return tools.ToolResult{}, err
	}
	kept := make([]webmcp.SiteSummary, 0, len(res.Sites))
	for _, site := range res.Sites {
		if browsertools.RememberedPageReadable(ctx, site.Origin) {
			kept = append(kept, site)
		}
	}
	if res.Withheld = len(res.Sites) - len(kept); res.Withheld > 0 {
		slog.InfoContext(ctx, "webmcp sites withheld under folder rules", "module", "tools.webmcp", "receipt", true,
			"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "tool_call_id", callID,
			"withheld", res.Withheld, "returned", len(kept))
	}
	res.Sites = kept
	return frameResult(ctx, "webmcp.sites", res, false)
}
