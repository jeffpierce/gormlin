package ledger

import (
	"context"
	"errors"
	"log/slog"
)

func logPragmaFailure(log *slog.Logger, id, name string, cause error) error {
	out := &PragmaError{ConnectionID: id, Name: name, Cause: cause}
	if errors.Is(cause, context.Canceled) {
		log.Info("ledger connection initialization canceled", "module", "ledger", "connection_id", id, "pragma", name, "outcome", "canceled", "error", out)
		return out
	}
	log.Error("ledger connection pragma readback", "module", "ledger", "connection_id", id, "pragma", name, "error", out)
	return out
}
