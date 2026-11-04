package credentialauthority

import (
	"errors"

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
	cause := ""
	if err != nil {
		cause = "metadata_read_failed"
		var typed seam.TypedError
		if errors.As(err, &typed) {
			cause = typed.UnderlyingCause.Type
		}
	}
	key := target.ReferenceID + "\x00" + target.RouteInstanceID + "\x00" + string(target.Mode)
	a.metadataMu.Lock()
	prior, reported := a.metadataCauses[key]
	if cause == "" {
		delete(a.metadataCauses, key)
	} else {
		if a.metadataCauses == nil {
			a.metadataCauses = map[string]string{}
		}
		a.metadataCauses[key] = cause
	}
	a.metadataMu.Unlock()
	args := []any{"module", "credential", "reference_id", target.ReferenceID, "route_instance_id", target.RouteInstanceID,
		"mode", target.Mode, "cause", cause, "prior_cause", prior,
		"effect", "the route that reads this credential is unavailable until the metadata read succeeds"}
	switch {
	case cause == "" && reported:
		a.log.Info("activation metadata target available", args...)
	case cause == "":
	case reported && prior == cause:
		a.log.Debug("activation metadata target unavailable", append(args, "repeat", true)...)
	default:
		a.log.Warn("activation metadata target unavailable", args...)
	}
}
