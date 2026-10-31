package webmcp

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// list reports the active tab's registered tools.
func (f *Family) list(ctx context.Context) (tools.ToolResult, error) {
	res, err := f.Host.List(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameResult(ctx, "webmcp.list", res, false)
}

// sites searches the Palace discovery index.
func (f *Family) sites(ctx context.Context, args arguments) (tools.ToolResult, error) {
	res, err := f.Host.Sites(ctx, args.Query, args.Limit)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameResult(ctx, "webmcp.sites", res, false)
}
