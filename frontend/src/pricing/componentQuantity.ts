import type { PricingComponent } from '../bridge/generated/pricing.gen';

/** "1 image at 0.053 each" for a per-item component, else its token count. */
export function componentQuantity(component: PricingComponent): string {
  if (component.units !== undefined) {
    const unit = component.unit || 'unit';
    const plural = component.units === 1 ? unit : `${unit}s`;
    return `${component.units.toLocaleString()} ${plural}${component.unit_price ? ` at ${component.unit_price} each` : ''}`;
  }
  return component.observed_tokens === undefined ? 'tokens not observed' : `${component.observed_tokens.toLocaleString()} tokens`;
}
