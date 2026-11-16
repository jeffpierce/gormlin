import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { CompatRouteView } from '../bridge/generated/providers.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { adminErrorText } from './adminErrorText';
import { CompatPriceFields } from './CompatPriceFields';
import { accountPricePlace, followPlace, priceProblem, type CompatPriceValues } from './compatPriceChoice';
import { priceFactText } from './compatHostWords';

interface PriceSettingProps {
  readonly client: HostClient; readonly accountID: string; readonly compat: CompatRouteView;
  readonly onSaved: () => Promise<unknown>;
}

/**
 * Set price for one OpenAI-compatible account. Closed, it is the Set price button and the last saved
 * line; open, the price form. `open` is the row's, so the row's warning can open it too.
 */
export function CompatPriceSetting({ open, onOpenChange, ...props }: PriceSettingProps & {
  readonly open: boolean; readonly onOpenChange: (open: boolean) => void;
}) {
  const [saved, setSaved] = useState<string | null>(null);
  if (open) return <PriceForm {...props} onClose={() => onOpenChange(false)} onDone={(line) => { setSaved(line); onOpenChange(false); }} />;
  return <>
    <div className="providerAccounts__actions">
      <button type="button" aria-expanded={false} onClick={() => { setSaved(null); onOpenChange(true); }}>Set price</button>
    </div>
    {saved && <p className="providerAccounts__meta" role="status"><StatusIndicator state={stateFor('completed')} showWord={false} />{saved}</p>}
  </>;
}

/** The host's sentence for a refused save, without the code it travels with. */
function refusalText(cause: unknown): string {
  const message = cause !== null && typeof cause === 'object' && 'message' in cause && typeof cause.message === 'string' ? cause.message : '';
  return message || adminErrorText(cause, 'The price was not saved.');
}

/**
 * The add form's price choices for where the host is, then Save. It starts from the saved price, or from a
 * typed price with the reason when the saved one is not offered (a host off this computer with no price).
 * Save looks unavailable until the price is one the host accepts, and stays focusable. The host changes only
 * the route's price, and the next request is priced from it.
 */
function PriceForm({ client, accountID, compat, onSaved, onClose, onDone }: PriceSettingProps & {
  readonly onClose: () => void; readonly onDone: (line: string) => void;
}) {
  const place = accountPricePlace(compat);
  const [start] = useState(() => followPlace({ priceSource: compat.price_source, inputPrice: compat.operator_input_per_million ?? '',
    outputPrice: compat.operator_output_per_million ?? '' }, place, true));
  const [values, setValues] = useState<CompatPriceValues>(start.values);
  const [note, setNote] = useState<string | undefined>(start.note);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const canSave = !busy && priceProblem(values, place) === undefined;
  const save = async () => {
    if (!canSave) return;
    setBusy(true); setError(null);
    const input = values.inputPrice.trim(), output = values.outputPrice.trim();
    try {
      await client.updateProviderAccount({ accountID, action: 'set_price', price: { source: values.priceSource, input, output } });
      onDone(`Price saved: ${priceFactText(values.priceSource, input, output)}. New requests are priced from it.`);
      await onSaved();
    } catch (cause) { setError(refusalText(cause)); setBusy(false); }
  };
  return <form className="compatHost__probe" aria-label={`Set price for ${compat.display_name}`} onSubmit={(e) => { e.preventDefault(); void save(); }}>
    <CompatPriceFields place={place} values={values} note={note} disabled={busy} legend="Price" focusFirst
      onChange={(patch) => { setValues((old) => ({ ...old, ...patch })); setNote(undefined); setError(null); }} />
    <div className="providerAccounts__actions">
      <button type="submit" className="providerAccounts__primary" aria-disabled={!canSave}>{busy ? 'Saving' : 'Save'}</button>
      <button type="button" disabled={busy} onClick={onClose}>Close</button>
    </div>
    {error && <p className="providerAccounts__cause" role="alert"><StatusIndicator state={stateFor('failed')} showWord={false} />{error}</p>}
  </form>;
}
