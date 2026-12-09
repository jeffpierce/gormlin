package main

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	provanthropic "github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// providerOpenError carries a fixed operator cause separately from private logs.
type providerOpenError struct {
	cause string
	err   error
}

func (e *providerOpenError) Error() string                 { return "provider host: " + e.cause }
func (e *providerOpenError) Unwrap() error                 { return e.err }
func providerOpeningFailure(cause string, err error) error { return &providerOpenError{cause, err} }

// Opening owns no publication or configuration writer. On success the caller
// owns resources even when a later route preparation must retry.
func openHostProviderResources(ctx context.Context, authority *config.Authority, db *homes.Homes, usageStore *usage.Store, flags cliFlags, log *slog.Logger, registry *tools.Registry) (*providerhost.Resources, providerhost.BootstrapOptions, error) {
	return openHostProviderResourcesForLifetime(ctx, ctx, authority, db, usageStore, flags, log, registry)
}

func openHostProviderResourcesForLifetime(ctx, lifetime context.Context, authority *config.Authority, db *homes.Homes, usageStore *usage.Store, flags cliFlags, log *slog.Logger, registry *tools.Registry) (*providerhost.Resources, providerhost.BootstrapOptions, error) {
	options := providerhost.BootstrapOptions{}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		return nil, options, providerOpeningFailure("configuration_unavailable", err)
	}
	binary, err := providerHostBinary(snapshot, flags)
	if err != nil {
		return nil, options, providerOpeningFailure("native_executable_invalid", err)
	}
	options.CodexExecutable = binary
	key, err := openProviderFingerprintKey(ctx, authority, snapshot, true)
	if err != nil {
		return nil, options, providerOpeningFailure("fingerprint_key_unavailable", err)
	}
	definitions := func() []tools.ToolDefinition { return nil }
	if registry != nil {
		definitions = func() []tools.ToolDefinition {
			return toolspalace.ModelFacingDefinitions(registry.Definitions())
		}
	}
	maxTokens := int(snapshot.Config.MaxTokens)
	if maxTokens == 0 {
		maxTokens = anthropicMaxTokens
	}
	resources, err := providerhost.Open(ctx, providerhost.Options{
		Lifetime: lifetime,
		Homes:    db, Config: authority, FingerprintKey: key,
		RequestCodec: anthropicRequestCodec{maxTokens: maxTokens, definitions: definitions, logger: log},
		StreamCodec:  provanthropic.NewSSECodec(log), CodexExecutable: binary,
		ManagedHomeRoot:   filepath.Join(snapshot.Config.DataRoot, "providers", "native-homes"),
		GuardLogPath:      filepath.Join(snapshot.Config.DataRoot, "logs", "jobguard.log.jsonl"),
		NativeEnvironment: providerHostEnvironment, Logger: log, Usage: usageStore,
		ToolDefinitions: func() []seam.ToolDefinition {
			var out []seam.ToolDefinition
			for _, d := range definitions() {
				out = append(out, seam.ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema})
			}
			return out
		},
	})
	if err != nil {
		return nil, options, providerOpeningFailure("provider_resources_unavailable", err)
	}
	if resources != nil && resources.Credentials != nil {
		enrolledCredentials.Store(resources.Credentials)
	}
	return resources, options, nil
}
