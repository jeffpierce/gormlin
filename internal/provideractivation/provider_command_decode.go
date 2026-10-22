package provideractivation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnmarshalJSON retains saved enrollment command identity from the former
// single-mode grant encoding. New commands encode each mode independently.
// This changes no ledger schema or historical migration bytes.
func (c *ProviderCommand) UnmarshalJSON(data []byte) error {
	type plain ProviderCommand
	var wire struct {
		*plain
		RouteGrantRevisions json.RawMessage
	}
	var decoded plain
	wire.plain = &decoded
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*c = ProviderCommand(decoded)
	if len(wire.RouteGrantRevisions) == 0 || string(wire.RouteGrantRevisions) == "null" {
		return nil
	}
	var grants map[string]map[seam.ExecutionMode]int64
	if err := json.Unmarshal(wire.RouteGrantRevisions, &grants); err == nil {
		c.RouteGrantRevisions = grants
		return nil
	}
	var legacy map[string]int64
	if err := json.Unmarshal(wire.RouteGrantRevisions, &legacy); err != nil {
		return err
	}
	grants = make(map[string]map[seam.ExecutionMode]int64, len(legacy))
	for id, revision := range legacy {
		route, exists := desiredRoute(c.Config.Desired, id)
		if !exists || len(route.Modes) != 1 {
			return failure("legacy_route_grant_identity_invalid")
		}
		grants[id] = map[seam.ExecutionMode]int64{route.Modes[0]: revision}
	}
	c.RouteGrantRevisions = grants
	c.legacyGrantEncoding = true
	return nil
}
