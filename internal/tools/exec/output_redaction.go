package exec

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func recordExecOutputRedaction(ctx context.Context, count int) {
	operationID := tools.ExecutionContextFrom(ctx).OperationID
	if operationID == "" {
		operationID = seam.NewOpaqueID()
	}
	decision, cause := "pass", "no credential-shaped values found in command output"
	if count > 0 {
		decision, cause = "redact", "command output contained credential-shaped values"
	}
	slog.InfoContext(ctx, "exec output credential redaction evaluated",
		"module", "tools.exec", "operation_id", string(operationID),
		"decision", decision, "cause", cause,
		"redacted_credential_values", count, "receipt", true)
}
