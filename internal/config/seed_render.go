package config

// seed_render.go — the BOOT RECEIPT: one line per effective configuration field,
// naming its value and the layer that supplied it.
//
// W-native; no quarry provenance. The quarry logged no per-field configuration
// receipt at all, which is the gap CLAUDE.md's "Debug logging must be extensive
// enough that needing to read code to diagnose an ordinary issue is a smell"
// closes here: an operator asking "why is this value what it is" reads the layer
// off this receipt instead of reconstructing Seed's precedence from source.
//
// Named split of internal/config/seed.go at the rendering boundary, for
// CLAUDE.md's 300-line bound. The three palace.* renderers this file calls live in
// seed_authority_fields_render.go beside the audit that added those rows.
//
// Nothing secret is rendered. Every field below is a path, a mode word, a number
// or a loopback address; credential material lives behind
// ClaudeCredentialsPath (a path, not a secret) and is never read here.

import (
	"fmt"
	"strings"
)

func renderedSources(cfg Config, from map[string]string) []Source {
	values := []struct {
		field string
		value string
	}{
		{field: "DataRoot", value: cfg.DataRoot},
		{field: "DebugModules", value: renderDebug(cfg.DebugModules)},
		{field: "SkillsDirectories", value: renderSkillsDirectories(cfg)},
		{field: "LedgerPath", value: cfg.LedgerPath},
		{field: "ShellUDF", value: cfg.ShellUDF},
		{field: "CodexHome", value: cfg.CodexHome},
		{field: "ClaudeCredentialsPath", value: cfg.ClaudeCredentialsPath},
		{field: "BrowserHomepage", value: cfg.BrowserHomepage},
		{field: "BrowserSearchURLPrefix", value: fmt.Sprintf("configured=%t", cfg.BrowserSearchURLPrefix != "")},
		{field: "BrowserSidebarWidth", value: fmt.Sprintf("%d", cfg.BrowserSidebarWidth)},
		{field: "LoggingLevel", value: cfg.LoggingLevel},
		{field: "LoggingFormat", value: cfg.LoggingFormat},
		{field: "LoggingFilePath", value: cfg.LoggingFilePath},
		{field: "LoggingRetentionBudgetBytes", value: fmt.Sprintf("%d", cfg.LoggingRetentionBudgetBytes)},
		{field: "SessionMode", value: cfg.SessionMode},
		{field: "Composer", value: fmt.Sprintf("send_hold_ms=%d", composerSettings(cfg).SendHoldMS)},
		{field: "ShowThinkingByDefault", value: fmt.Sprintf("%t", !cfg.HideThinkingByDefault)},
		{field: "BrowserSidebarCollapsedByDefault", value: fmt.Sprintf("%t", cfg.BrowserTrailCollapsedByDefault)},
		{field: "CronEnabled", value: fmt.Sprintf("%t", cfg.CronSchedulerEnabled())},
		{field: "Onboarding", value: cfg.Onboarding},
		{field: "PageAccessibilityPolicy", value: cfg.PageAccessibilityPolicy},
		{field: "MaxTokens", value: fmt.Sprintf("%d", cfg.MaxTokens)},
		{field: "ThinkingLevel", value: cfg.ThinkingLevel},
		{field: "Temperature", value: fmt.Sprintf("%g", cfg.Temperature)},
		{field: "ContextCompaction", value: renderContextCompaction(cfg.ContextCompaction)},
		{field: "EditorExecutable", value: cfg.EditorExecutable},
		{field: "EditorArguments", value: fmt.Sprintf("%v", cfg.EditorArguments)},
		{field: "MemoryDatabaseDirectory", value: cfg.MemoryDatabaseDirectory},
		{field: "MemoryDefaultDatabase", value: cfg.MemoryDefaultDatabase},
		{field: "MemoryEmbeddingOllamaURL", value: cfg.MemoryEmbeddingOllamaURL},
		{field: "MemoryEmbeddingModel", value: cfg.MemoryEmbeddingModel},
		{field: "MemoryEmbeddingKeepAlive", value: cfg.MemoryEmbeddingKeepAlive},
		{field: "MemoryEmbeddingTimeout", value: fmt.Sprintf("%d", cfg.MemoryEmbeddingTimeout)},
		{field: "Bindings", value: fmt.Sprintf("%v", cfg.Bindings)},
		// The three palace.* fields ruling 71 added to this layer report their
		// effective value beside the layer that supplied it, exactly as every row
		// above does. None carries a secret: the face's rendered value is its
		// enabled flag, label, configured listen address and family names (the
		// EFFECTIVE bound address is the face's own receipt, never assumed here),
		// similarity is four numbers, and profiles renders names and database names
		// only. seed_authority_fields_render.go holds the three renderers.
		{field: "PalaceToolFaces", value: renderPalaceToolFaces(cfg.PalaceToolFaces)},
		{field: "PalaceSimilarity", value: renderPalaceSimilarity(cfg.PalaceSimilarity)},
		{field: "PalaceProfiles", value: renderPalaceProfiles(cfg.PalaceProfiles)},
		{field: "TimeLimits", value: fmt.Sprintf("count=%d", len(cfg.TimeLimits))},
		{field: "MoneyLimits", value: fmt.Sprintf("count=%d", len(cfg.MoneyLimits))},
		{field: "MCPServers", value: fmt.Sprintf("count=%d", len(cfg.MCPServers))},
		{field: "BillingSources", value: fmt.Sprintf("count=%d", len(cfg.BillingSources))},
		{field: "ReviewCoAuthorLines", value: fmt.Sprintf("count=%d", len(cfg.ReviewCoAuthorLines))},
	}
	sources := make([]Source, 0, len(values))
	for _, field := range values {
		sources = append(sources, Source{
			Field: field.field,
			From:  from[field.field],
			Value: field.value,
		})
	}
	return sources
}

func renderDebug(modules []string) string {
	return strings.Join(modules, ",")
}
