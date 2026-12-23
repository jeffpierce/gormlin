package config

import "github.com/jeffpierce/gormlin/internal/seam"

func cloneGeneralPatch(p *seam.GeneralPatch) *seam.GeneralPatch {
	if p == nil {
		return nil
	}
	v := *p
	if v.DefaultPermissionTier != nil {
		tier := *v.DefaultPermissionTier
		v.DefaultPermissionTier = &tier
	}
	if v.ContextCompaction != nil {
		policy := *v.ContextCompaction
		v.ContextCompaction = &policy
	}
	if v.WorkspaceRoot != nil {
		value := *v.WorkspaceRoot
		v.WorkspaceRoot = &value
	}
	if v.BrowserHomepage != nil {
		homepage := *v.BrowserHomepage
		v.BrowserHomepage = &homepage
	}
	if v.BrowserDownloadDirectory != nil {
		dir := *v.BrowserDownloadDirectory
		v.BrowserDownloadDirectory = &dir
	}
	if v.LoggingLevel != nil {
		level := *v.LoggingLevel
		v.LoggingLevel = &level
	}
	if v.LoggingFormat != nil {
		format := *v.LoggingFormat
		v.LoggingFormat = &format
	}
	if v.LoggingFilePath != nil {
		path := *v.LoggingFilePath
		v.LoggingFilePath = &path
	}
	if v.LoggingRetentionBudgetBytes != nil {
		budget := *v.LoggingRetentionBudgetBytes
		v.LoggingRetentionBudgetBytes = &budget
	}
	if v.LoggingRetentionDays != nil {
		days := *v.LoggingRetentionDays
		v.LoggingRetentionDays = &days
	}
	if v.DAGReplayTotalBytes != nil {
		value := *v.DAGReplayTotalBytes
		v.DAGReplayTotalBytes = &value
	}
	if v.DAGReplayMaxRecords != nil {
		value := *v.DAGReplayMaxRecords
		v.DAGReplayMaxRecords = &value
	}
	if v.DAGReplayPerRunBytes != nil {
		value := *v.DAGReplayPerRunBytes
		v.DAGReplayPerRunBytes = &value
	}
	if v.ComposerHistoryEntries != nil {
		value := *v.ComposerHistoryEntries
		v.ComposerHistoryEntries = &value
	}
	if v.Onboarding != nil {
		value := *v.Onboarding
		v.Onboarding = &value
	}
	if v.PersonName != nil {
		value := *v.PersonName
		v.PersonName = &value
	}
	if v.PageAccessibilityPolicy != nil {
		value := *v.PageAccessibilityPolicy
		v.PageAccessibilityPolicy = &value
	}
	if v.SessionMode != nil {
		mode := *v.SessionMode
		v.SessionMode = &mode
	}
	if v.MaxTokens != nil {
		maxTokens := *v.MaxTokens
		v.MaxTokens = &maxTokens
	}
	if v.SessionBudgetTokens != nil {
		budget := *v.SessionBudgetTokens
		v.SessionBudgetTokens = &budget
	}
	if v.ThinkingLevel != nil {
		level := *v.ThinkingLevel
		v.ThinkingLevel = &level
	}
	if v.Temperature != nil {
		temperature := *v.Temperature
		v.Temperature = &temperature
	}
	if v.EditorExecutable != nil {
		executable := *v.EditorExecutable
		v.EditorExecutable = &executable
	}
	if v.EditorArguments != nil {
		arguments := cloneStrings(*v.EditorArguments)
		v.EditorArguments = &arguments
	}
	if v.MemoryDatabaseDirectory != nil {
		value := *v.MemoryDatabaseDirectory
		v.MemoryDatabaseDirectory = &value
	}
	if v.MemoryDefaultDatabase != nil {
		value := *v.MemoryDefaultDatabase
		v.MemoryDefaultDatabase = &value
	}
	if v.MemoryEmbeddingOllamaURL != nil {
		value := *v.MemoryEmbeddingOllamaURL
		v.MemoryEmbeddingOllamaURL = &value
	}
	if v.MemoryEmbeddingModel != nil {
		value := *v.MemoryEmbeddingModel
		v.MemoryEmbeddingModel = &value
	}
	if v.MemoryEmbeddingKeepAlive != nil {
		value := *v.MemoryEmbeddingKeepAlive
		v.MemoryEmbeddingKeepAlive = &value
	}
	if v.MemoryEmbeddingAccountID != nil {
		value := *v.MemoryEmbeddingAccountID
		v.MemoryEmbeddingAccountID = &value
	}
	if v.MemoryEmbeddingContextTokens != nil {
		value := *v.MemoryEmbeddingContextTokens
		v.MemoryEmbeddingContextTokens = &value
	}
	if v.MemoryEmbeddingTimeout != nil {
		value := *v.MemoryEmbeddingTimeout
		v.MemoryEmbeddingTimeout = &value
	}
	if v.RoutingDecisionKeepAlive != nil {
		value := *v.RoutingDecisionKeepAlive
		v.RoutingDecisionKeepAlive = &value
	}
	if v.WebSearchBraveKey != nil {
		value := *v.WebSearchBraveKey
		v.WebSearchBraveKey = &value
	}
	if v.WebSearchDuckDuckGoFallback != nil {
		value := *v.WebSearchDuckDuckGoFallback
		v.WebSearchDuckDuckGoFallback = &value
	}
	if v.AgentsCanReadPrivateTabs != nil {
		value := *v.AgentsCanReadPrivateTabs
		v.AgentsCanReadPrivateTabs = &value
	}
	if v.BlockPopupsInPrivateTabs != nil {
		value := *v.BlockPopupsInPrivateTabs
		v.BlockPopupsInPrivateTabs = &value
	}
	if v.ShowThinkingByDefault != nil {
		value := *v.ShowThinkingByDefault
		v.ShowThinkingByDefault = &value
	}
	if v.BrowserSidebarCollapsedByDefault != nil {
		value := *v.BrowserSidebarCollapsedByDefault
		v.BrowserSidebarCollapsedByDefault = &value
	}
	if v.BrowserSearchURLPrefix != nil {
		value := *v.BrowserSearchURLPrefix
		v.BrowserSearchURLPrefix = &value
	}
	if v.BrowserSidebarWidth != nil {
		value := *v.BrowserSidebarWidth
		v.BrowserSidebarWidth = &value
	}
	return &v
}
