package providerruntime

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteUnavailable records an observed preparation failure for exactly one
// account and route. Generation is an internal resource version, never an
// operator qualification requirement. The activation owner chooses bounded,
// nonsecret causes and messages; raw provider bodies do not belong here.
type RouteUnavailable struct {
	RouteInstanceID seam.OpaqueID
	AccountID       seam.OpaqueID
	RouteTypeID     seam.OpaqueID
	Generation      int
	Stage           string
	Cause           string
	ValidationRule  string `json:"validation_rule,omitempty"`
	Message         string
	CommandID       seam.OpaqueID
	ObservedAt      time.Time
}

func (c *Candidate) MarkUnavailable(row RouteUnavailable) error {
	if c == nil || c.registry == nil {
		return runtimeError("ERR-RUNTIME-CANDIDATE-OWNER", "route failure has no runtime candidate")
	}
	r := c.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.state != candidatePrepared || row.RouteInstanceID == "" || row.AccountID == "" || row.RouteTypeID == "" {
		return runtimeError("ERR-RUNTIME-CANDIDATE-STATE", "route failure requires a prepared candidate and exact identity")
	}
	if c.unavailable == nil {
		c.unavailable = map[seam.OpaqueID]RouteUnavailable{}
	}
	if row.ObservedAt.IsZero() {
		row.ObservedAt = r.clock()
	}
	c.unavailable[row.RouteInstanceID] = row
	r.log.Debug("provider route unavailable recorded", "module", "config", "component", "route-runtime", "effect", "route excluded from this candidate; the activation layer reports the transition",
		"revision", c.revision, "route_instance_id", row.RouteInstanceID, "account_id", row.AccountID,
		"route_type_id", row.RouteTypeID, "generation", row.Generation, "stage", row.Stage,
		"cause", row.Cause, "validation_rule", row.ValidationRule, "command_id", row.CommandID)
	return nil
}

func copyUnavailable(in map[seam.OpaqueID]RouteUnavailable) map[seam.OpaqueID]RouteUnavailable {
	out := make(map[seam.OpaqueID]RouteUnavailable, len(in))
	for id, row := range in {
		out[id] = row
	}
	return out
}
