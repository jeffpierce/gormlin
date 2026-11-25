package config

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rotated log segments older than LoggingRetentionDays are removed on the next
// retention pass; the bounds are diag's default and maximum ages in days.
const (
	defaultLoggingRetentionDays = int(diag.DefaultLogRetentionAge / (24 * time.Hour))
	minLoggingRetentionDays     = 1
	maxLoggingRetentionDays     = int(diag.MaxLogRetentionAge / (24 * time.Hour))
)

func applyBrowserHomepageGeneral(c Config, patch *seam.GeneralPatch) Config {
	if patch != nil && patch.BrowserHomepage != nil {
		c.BrowserHomepage = *patch.BrowserHomepage
	}
	return c
}

func applyWorkspaceGeneral(c *Config, patch *seam.GeneralPatch) error {
	if patch == nil || patch.WorkspaceRoot == nil {
		return nil
	}
	if err := validateWorkspaceSelection(*patch.WorkspaceRoot); err != nil {
		return invalidPolicy(err.Error())
	}
	c.Tools.WorkspaceRoot = *patch.WorkspaceRoot
	return nil
}

func applyLoggingGeneral(c Config, patch *seam.GeneralPatch) Config {
	if patch == nil {
		return c
	}
	if patch.LoggingLevel != nil {
		c.LoggingLevel = *patch.LoggingLevel
	}
	if patch.LoggingFormat != nil {
		c.LoggingFormat = *patch.LoggingFormat
	}
	if patch.LoggingFilePath != nil {
		c.LoggingFilePath = *patch.LoggingFilePath
	}
	if patch.LoggingRetentionBudgetBytes != nil {
		c.LoggingRetentionBudgetBytes = *patch.LoggingRetentionBudgetBytes
	}
	if patch.LoggingRetentionDays != nil {
		c.LoggingRetentionDays = *patch.LoggingRetentionDays
	}
	return c
}
