package config

import (
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const FreshEmptyProviderOrigin = "fresh-empty-v1"

// LegacyAdoptedProviderOrigin records desired-graph provenance. Each missing
// credential source is still retried; this is never an enrollment-done flag.
const LegacyAdoptedProviderOrigin = "legacy-adopted-v1"

// InitialSeedOptions is a composition choice, not an operator-editable setting.
// Existing canonical state and explicit bootstrap files always take precedence.
type InitialSeedOptions struct {
	FreshEmptyProviders bool
	ProfileRelocation   *ProfileRelocation
}

// PathDefaults does not read embedded provider catalogs or resolve models.
func PathDefaults() Config {
	home := userHomeDir()
	root, err := appdata.DefaultRoot()
	if err != nil {
		panic(err)
	}
	contextCompaction := seam.DefaultContextCompactionSettings()
	cronEnabled := false
	return Config{DataRoot: root, LedgerPath: ledgerPath(root),
		ShellUDF: filepath.Join(root, "shell-udf"), CodexHome: filepath.Join(home, ".codex"),
		ClaudeCredentialsPath:   filepath.Join(home, ".claude", ".credentials.json"),
		MemoryDatabaseDirectory: filepath.Join(root, "memory"), MemoryDefaultDatabase: defaultMemoryDatabase,
		MemoryEmbeddingOllamaURL: defaultMemoryEmbeddingOllamaURL, MemoryEmbeddingModel: defaultMemoryEmbeddingModel,
		MemoryEmbeddingKeepAlive: defaultMemoryEmbeddingKeepAlive, MemoryEmbeddingTimeout: defaultMemoryEmbeddingTimeout,
		BrowserHomepage: defaultBrowserHomepage, LoggingLevel: defaultLoggingLevel, LoggingFormat: defaultLoggingFormat, SessionMode: defaultSessionMode,
		LoggingRetentionBudgetBytes: defaultLoggingRetentionBudgetBytes,
		BrowserSearchURLPrefix:      defaultBrowserSearchURLPrefix, BrowserSidebarWidth: defaultBrowserSidebarWidth,
		MaxTokens: defaultMaxTokens, ThinkingLevel: defaultThinkingLevel, Temperature: defaultTemperature,
		ContextCompaction: &contextCompaction, CronEnabled: &cronEnabled}
}

// CronSchedulerEnabled keeps pre-master snapshots running as they did before
// this field existed. Fresh defaults carry an explicit false pointer.
func (c Config) CronSchedulerEnabled() bool {
	return c.CronEnabled == nil || *c.CronEnabled
}

func freshEmptyProviderSeed(seed Config) Config {
	seed.ProviderOrigin = FreshEmptyProviderOrigin
	seed.Providers = &ProviderState{Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}}
	seed.Bindings = nil
	return seed
}

// IsFreshEmptyProviderConfiguration qualifies key initialization, not enrollment.
// The origin persists after enrollment; the complete empty graph check does not.
func IsFreshEmptyProviderConfiguration(c Config) bool {
	if c.ProviderOrigin != FreshEmptyProviderOrigin || c.Providers == nil {
		return false
	}
	d := c.Providers.Desired
	return d.SchemaVersion == providerconfig.SchemaVersion && len(d.Vendors) == 0 &&
		len(d.Accounts) == 0 && len(d.BillingLanes) == 0 && len(d.Credentials) == 0 &&
		len(d.Routes) == 0 && len(d.Bindings) == 0 && len(d.DisplayOrder) == 0 &&
		len(d.Fallbacks) == 0 && d.Defaults.Conversation == nil && len(c.Providers.RouteGenerations) == 0
}
