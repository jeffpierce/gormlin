package mcpclient

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This describes the assembled launch, not a running process or a security
// guarantee inferred from the persisted "os" mode name. Only names are logged.
func logStdioLaunchPolicy(ctx context.Context, log *slog.Logger, server string, operationID seam.OpaqueID, generation, revision uint64, container bool, withheld, targets, sources []string) {
	attrs := []any{"module", "mcp.client", "operation_id", operationID, "server", server,
		"generation", generation, "config_revision", revision, "receipt", true,
		"explicit_environment_names", targets, "explicit_source_names", sources}
	if container {
		attrs = append(attrs, "mode", "container", "decision", "container_configured_environment",
			"runtime_cli_withheld_provider_names", withheld,
			"cause", "runtime CLI excludes known inherited provider credentials unless configured; container receives only configured host variables, plus its image environment")
	} else {
		attrs = append(attrs, "mode", "os", "decision", "host_unrestricted", "mechanism", "none",
			"cause", "host server inherits the host environment including credentials plus configured overrides; data root and credential stores are not hidden")
	}
	log.InfoContext(ctx, "mcp client stdio launch prepared", attrs...)
}
