import type { UsageWindowValuation } from '../bridge/generated/usage.gen';

export const OLLAMA_RATE_PROVENANCE = "estimated from Ollama's published rates, not an actual charge";

export function hasOllamaEstimate(valuation?: UsageWindowValuation): boolean {
  return valuation?.models.some((model) => model.vendor_id.toLowerCase() === 'ollama'
    && model.kind === 'estimated_api_cost' && model.intended_class !== 'local' && model.valued_attempts > 0) ?? false;
}

export function hasOllamaVendor(vendorIds: readonly string[]): boolean {
  return vendorIds.some((vendor) => vendor.toLowerCase() === 'ollama'
    || vendor.toLowerCase() === 'vendor-ollama');
}

