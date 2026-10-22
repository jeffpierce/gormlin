package pricing

const mappingDebugNameCap = 50

// logMappingDebug explains identity mapping at Debug: counts plus which model
// IDs/names matched nothing on each side. Lists are capped with an omitted count.
func (s *Store) logMappingDebug(operationID, vendor string, m identityMapping) {
	if m.Authority != "present" {
		s.log.Debug("published pricing identity mapping skipped", "module", "pricing", "operation_id", operationID,
			"vendor_id", vendor, "inventory_authority", m.Authority, "inventory_error_cause", m.ErrorCause)
		return
	}
	inv, invOmitted := capNames(m.InventoryWithoutRate, mappingDebugNameCap)
	pub, pubOmitted := capNames(m.RateWithoutInventory, mappingDebugNameCap)
	s.log.Debug("published pricing identity mapping", "module", "pricing", "operation_id", operationID,
		"vendor_id", vendor, "identity_count", m.IdentityCount, "mapped_rate_count", m.MappedRateCount,
		"unmapped_rate_count", m.UnmappedCount,
		"inventory_without_rate_count", len(m.InventoryWithoutRate), "inventory_without_rate", inv, "inventory_without_rate_omitted", invOmitted,
		"rate_without_inventory_count", len(m.RateWithoutInventory), "rate_without_inventory", pub, "rate_without_inventory_omitted", pubOmitted)
}
