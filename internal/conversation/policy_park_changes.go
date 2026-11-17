package conversation

import "github.com/jeffpierce/gormlin/internal/statewatch"

// policyParkChanges is raised whenever a policy hold or its ruling is created
// or changes state, in this process's one registry (policy_registry.go).
var policyParkChanges statewatch.Hub

// SubscribePolicyParks returns a signal raised whenever a policy park is
// created, ruled on, resumed or settled. The host's park recovery reads the
// active parks again only then.
func (s *Store) SubscribePolicyParks() *statewatch.Signal {
	return policyParkChanges.Subscribe()
}

// policyParkChanged reports a registry change. It never blocks, so callers may
// hold policyHolds.mu.
func policyParkChanged() { policyParkChanges.WakeAll() }
