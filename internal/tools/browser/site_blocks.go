package browser

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type SiteBlockCause string

const (
	SiteBlockCausePolicyCheckFailed     SiteBlockCause = "policy_check_failed"
	SiteBlockCausePolicyCheckOverloaded SiteBlockCause = "policy_check_overloaded"
	SiteBlockCausePolicyCheckTimeout    SiteBlockCause = "policy_check_timeout"
	SiteBlockCauseConfiguredRuleDenied  SiteBlockCause = "configured_rule_denied"
	SiteBlockCauseInvalidURL            SiteBlockCause = "invalid_url"
	SiteBlockCauseDNSNameNotFound       SiteBlockCause = "dns_name_not_found"
	SiteBlockCauseDNSLookupTimeout      SiteBlockCause = "dns_lookup_timeout"
	SiteBlockCauseDNSLookupFailed       SiteBlockCause = "dns_lookup_failed"
)

type SiteBlock struct {
	TabID   string         `json:"tab_id"`
	HopKind string         `json:"hop_kind"`
	Site    string         `json:"site"` // the blocked host
	URL     string         `json:"url"`
	Rule    string         `json:"rule"`
	Cause   SiteBlockCause `json:"cause,omitempty"`
	Error   string         `json:"error,omitempty"`
	Effect  string         `json:"effect"`
	Message string         `json:"message"`
}

// SiteBlocks are the refusals since the agent's last call. LeftOut counts those
// that are not listed.
type SiteBlocks struct {
	Blocks  []SiteBlock `json:"site_blocks"`
	LeftOut int         `json:"site_blocks_left_out,omitempty"`
}

func reportSiteBlocks(ctx context.Context, result tools.ToolResult, actionErr error, blocks SiteBlocks) (tools.ToolResult, error) {
	if len(blocks.Blocks) == 0 && blocks.LeftOut == 0 {
		return result, actionErr
	}
	note, err := tools.JSONResult(blocks)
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
