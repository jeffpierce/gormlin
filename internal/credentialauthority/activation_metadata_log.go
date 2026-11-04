package credentialauthority

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteMetadataOutcome logs a metadata target's transitions, not its polls. The
// taskbar badge and the alerts surface each read provider topology, and so this
// metadata, every 2 s; activation and route recovery read it again. A target
// that becomes unavailable, or changes cause, is a WARN once; the same cause
// repeating is DEBUG; a target that becomes available again is INFO.
func (a *Authority) noteMetadataOutcome(target ResolveTarget, err error) {
	if a == nil || a.log == nil {
		return
	}
	key := target.ReferenceID + "|" + target.RouteInstanceID + "|" + string(target.Mode)
	args := []any{"module", "credential", "reference_id", target.ReferenceID, "route_instance_id", target.RouteInstanceID,
		"mode", target.Mode, "effect", "the route that reads this credential is unavailable until the metadata read succeeds"}
	if err == nil {
		a.metadataOutcomes.Recover(a.log, key, "activation metadata target available", args...)
		return
	}
	cause := "metadata_read_failed"
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause = typed.UnderlyingCause.Type
	}
	a.metadataOutcomes.Fail(a.log, slog.LevelWarn, key, cause, "activation metadata target unavailable", append(args, "cause", cause)...)
}
