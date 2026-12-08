package browser

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type SiteBlock struct {
	TabID   string `json:"tab_id"`
	HopKind string `json:"hop_kind"`
	URL     string `json:"url"`
	Rule    string `json:"rule"`
	Effect  string `json:"effect"`
}

func reportSiteBlocks(ctx context.Context, result tools.ToolResult, actionErr error, blocks []SiteBlock) (tools.ToolResult, error) {
	if len(blocks) == 0 {
		return result, actionErr
	}
	note, err := tools.JSONResult(struct {
		Blocked []SiteBlock `json:"site_blocks"`
	}{Blocked: blocks})
	if err != nil {
		return result, err
	}
	note, err = frameToolResult(ctx, NewWebContentSecurity("browser.site_blocks"), note)
	if err != nil {
		return result, err
	}
	if actionErr != nil {
		return result, fmt.Errorf("%w\n\n%s", actionErr, note.Content)
	}
	if result.Content != "" {
		result.Content += "\n\n"
	}
	result.Content += note.Content
	result.Blocks = append(result.Blocks, note.Blocks...)
	return result, nil
}
