import type { MouseEvent } from 'react';
import type { CompatRouteView } from '../bridge/generated/providers.gen';
import { accountPricePlace, priceMissing } from './compatPriceChoice';
import { PRICE_MISSING_WARNING } from './compatHostWords';

/** True for an account saved at a host that is not on this computer with no price. */
export const compatAccountNeedsPrice = (compat: CompatRouteView | undefined): boolean =>
  compat !== undefined && priceMissing(compat.price_source, accountPricePlace(compat));

/**
 * The account row's one-line warning for such an account, with the control that fixes it: Set price opens
 * the row and its price setting. It sits in the row's summary, so the click is kept from toggling the row.
 */
export function CompatPriceWarning({ onSetPrice }: { readonly onSetPrice: () => void }) {
  const open = (event: MouseEvent<HTMLButtonElement>) => { event.preventDefault(); event.stopPropagation(); onSetPrice(); };
  return <span className="providerAccounts__cause" role="status">
    {PRICE_MISSING_WARNING} <button type="button" className="providerAccounts__choice" onClick={open}>Set price</button>
  </span>;
}
