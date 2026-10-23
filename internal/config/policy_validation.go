package config

import (
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

func validateSnapshot(c Config) (Config, error) {
	c = cloneConfig(c)
	// Snapshots written before BrowserHomepage existed are upgraded to the
	// documented default while they are read; the durable revision remains the
	// source of truth for later live edits.
	if c.BrowserHomepage == "" {
		c.BrowserHomepage = defaultBrowserHomepage
	}
	if c.BrowserSearchURLPrefix == "" {
		c.BrowserSearchURLPrefix = defaultBrowserSearchURLPrefix
	}
	if c.BrowserSidebarWidth == 0 {
		c.BrowserSidebarWidth = defaultBrowserSidebarWidth
	}
	if c.LoggingLevel == "" {
		c.LoggingLevel = defaultLoggingLevel
	}
	if c.LoggingFormat == "" {
		c.LoggingFormat = defaultLoggingFormat
	}
	if c.LoggingRetentionBudgetBytes == 0 {
		c.LoggingRetentionBudgetBytes = defaultLoggingRetentionBudgetBytes
	}
	if c.DefaultPermissionTier == "" {
		c.DefaultPermissionTier = seam.PermissionTierFull
	}
	if err := validatePermissionTiers(c); err != nil {
		return Config{}, err
	}
	if c.SessionMode == "" {
		c.SessionMode = defaultSessionMode
	}
	if c.MaxTokens == 0 {
		c.MaxTokens = defaultMaxTokens
	}
	if c.ThinkingLevel == "" {
		c.ThinkingLevel = defaultThinkingLevel
	}
	if c.MemoryDatabaseDirectory == "" {
		c.MemoryDatabaseDirectory = filepath.Join(c.DataRoot, "memory")
	}
	if c.MemoryDefaultDatabase == "" {
		c.MemoryDefaultDatabase = defaultMemoryDatabase
	}
	if c.MemoryEmbeddingOllamaURL == "" {
		c.MemoryEmbeddingOllamaURL = defaultMemoryEmbeddingOllamaURL
	}
	if c.MemoryEmbeddingModel == "" {
		c.MemoryEmbeddingModel = defaultMemoryEmbeddingModel
	}
	if c.MemoryEmbeddingKeepAlive == "" {
		c.MemoryEmbeddingKeepAlive = defaultMemoryEmbeddingKeepAlive
	}
	if c.MemoryEmbeddingTimeout == 0 {
		c.MemoryEmbeddingTimeout = defaultMemoryEmbeddingTimeout
	}
	if c.ContextCompaction == nil {
		policy := seam.DefaultContextCompactionSettings()
		c.ContextCompaction = &policy
	}
	if err := c.ContextCompaction.Validate(); err != nil {
		return Config{}, configError(seam.CodeConfigInvalid, "invalid_context_compaction", err.Error())
	}
	// A revision written before palace.similarity existed decodes as the ZERO
	// policy, and a zero threshold with a zero top-K is not "unset" — it is a
	// policy that admits every pair and retains none of them. It is upgraded to
	// the ruled default while it is read, exactly as BrowserHomepage above is,
	// and the durable revision stays the source of truth for later live edits.
	// palace.profiles has no such hazard (an absent list and an empty list are
	// the same state) and is only normalized to non-nil so every reader walks a
	// slice rather than branching on nil.
	if c.PalaceSimilarity == (seam.PalaceSimilarityPolicy{}) {
		c.PalaceSimilarity = DefaultPalaceSimilarity()
	}
	if c.PalaceProfiles == nil {
		c.PalaceProfiles = DefaultPalaceProfiles()
	}
	if c.MCPServers == nil {
		c.MCPServers = []seam.MCPServerConfig{}
	}
	if c.BillingSources == nil {
		c.BillingSources = []seam.BillingSourceConfig{}
	}
	if err := standingagent.ValidateReferences(c.StandingAgentRevisions); err != nil {
		return Config{}, configError(seam.CodeConfigInvalid, "invalid_standing_agent_references", err.Error())
	}
	if c.Providers != nil {
		state, compiled, err := providerProjection(c)
		if err != nil {
			return Config{}, configError(seam.CodeConfigInvalid, "invalid_provider_state", err.Error())
		}
		c.Providers = &state
		c.Bindings = append([]catalog.ModelBinding(nil), compiled.Bindings...)
	}
	mods, err := normalizeModules(c.DebugModules)
	if err != nil {
		return Config{}, err
	}
	c.DebugModules = mods
	if err := c.validateBase(); err != nil {
		return Config{}, configError(seam.CodeConfigInvalid, "invalid_snapshot", err.Error())
	}
	c.RequestLimits, _ = normalizeRequestLimits(c)
	c.TimeLimits, _ = normalizeTimeLimits(c)
	c.MoneyLimits, _ = normalizeMoneyLimits(c)
	return c, nil
}

func invalidPolicy(message string) error {
	return configError(seam.CodeConfigInvalid, "invalid_request_policy", message)
}

func normalizeModules(values []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	if len(values) == 1 && values[0] == "all" {
		for _, mod := range seam.Registry() {
			out = append(out, string(mod))
		}
		return out, nil
	}
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			name = strings.TrimSpace(name)
			if _, ok := seam.LookupModule(name); !ok {
				return nil, configError(seam.CodeConfigInvalid, "unknown_debug_module", "Choose registered debug module names.")
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out, nil
}

func routePolicyScope(scope seam.RequestLimitScope) bool {
	return scope.ModelBindingID == "" && scope.AccountID != "" && scope.RouteInstanceID != "" &&
		scope.VendorModelID != "" && scope.ExecutionMode.Valid() && scope.BillingLaneID != "" && scope.IntendedClass != ""
}

func routePolicyMetadata(c Config, scope seam.RequestLimitScope) (seam.UsageBindingMetadata, error) {
	if !routePolicyScope(scope) {
		return seam.UsageBindingMetadata{}, invalidPolicy("A route/model scope requires a complete model coordinate.")
	}
	if c.Providers == nil {
		var match *seam.UsageBindingMetadata
		for _, binding := range c.Bindings {
			coord := binding.Coordinate
			if string(coord.AccountID) != scope.AccountID || string(coord.RouteInstanceID) != scope.RouteInstanceID ||
				coord.VendorModelID != scope.VendorModelID || coord.ExecutionMode != scope.ExecutionMode {
				continue
			}
			metadata, err := BindingMetadata(c, coord)
			if err != nil || metadata.BillingLaneID != scope.BillingLaneID || metadata.IntendedClass != scope.IntendedClass {
				continue
			}
			if match != nil {
				return seam.UsageBindingMetadata{}, invalidPolicy("The legacy route/model target is ambiguous.")
			}
			copy := metadata
			match = &copy
		}
		if match == nil {
			return seam.UsageBindingMetadata{}, invalidPolicy("The route/model policy target is absent from configured providers.")
		}
		return *match, nil
	}
	for _, route := range c.Providers.Desired.Routes {
		if route.ID != scope.RouteInstanceID || route.AccountID != scope.AccountID || !route.Enabled {
			continue
		}
		choice := seam.RouteModelIntent{AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
			RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: c.Providers.RouteGenerations[route.ID],
			CredentialReference: seam.CredentialReferenceID(route.CredentialID), CredentialGeneration: 1,
			ConfigurationRevision: 1, BillingLaneID: seam.OpaqueID(scope.BillingLaneID), VendorModelID: scope.VendorModelID,
			ExecutionMode: scope.ExecutionMode}
		metadata, err := RouteModelMetadata(c, choice)
		if err != nil {
			return seam.UsageBindingMetadata{}, err
		}
		if metadata.BillingLaneID != scope.BillingLaneID || metadata.IntendedClass != scope.IntendedClass {
			return seam.UsageBindingMetadata{}, invalidPolicy("The route/model policy payer differs from the configured route payer.")
		}
		return metadata, nil
	}
	return seam.UsageBindingMetadata{}, invalidPolicy("The route/model policy target is absent from configured provider routes.")
}

func routePolicyTargetValid(c Config, scope seam.RequestLimitScope) bool {
	_, err := routePolicyMetadata(c, scope)
	return err == nil
}
