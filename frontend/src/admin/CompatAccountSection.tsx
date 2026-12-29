import { useId, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { CompatRouteView } from '../bridge/generated/providers.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { adminErrorText } from './adminErrorText';
import { CompatDialectTable } from './CompatDialectTable';
import { CompatProbeResult } from './CompatProbeResult';
import { useProbeOutcome } from './useProbeOutcome';
import { baseURLHost, dialectAllUnknown, priceFactText } from './compatHostWords';
import { CompatPriceSetting } from './CompatPriceSetting';

/** Host facts with Set price, the stored dialect, and the Probe this host control for one OpenAI-compatible account. */
export function CompatAccountSection({ client, accountID, compat, models, onProbed, priceOpen, onPriceOpen }: {
  readonly client: HostClient; readonly accountID: string; readonly compat: CompatRouteView;
  readonly models: readonly string[]; readonly onProbed: () => Promise<unknown>;
  readonly priceOpen: boolean; readonly onPriceOpen: (open: boolean) => void;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [model, setModel] = useState('');
  const [error, setError] = useState<string | null>(null);
  const { report, active, begin, settled, isCurrent, refreshStatus, hasCommand } = useProbeOutcome(client, accountID, onProbed, setError);
  const probe = async () => {
    if (active || model.trim() === '') return;
    const commandID = begin();
    if (!commandID) return;
    setError(null);
    try {
      await client.updateProviderAccount({ accountID, action: 'probe', model: model.trim(), commandID });
    } catch (cause) { if (isCurrent(commandID)) setError(adminErrorText(cause, 'The probe reply was not received. Checking its retained status; no request was repeated.')); }
    finally { settled(commandID); }
  };
  return <section className="compatHost__account" aria-label={`${compat.display_name} host details`}>
    <dl className="compatHost__facts">
      <div><dt>Host</dt><dd>{compat.display_name}</dd></div>
      <div><dt>Base URL host</dt><dd>{baseURLHost(compat.base_url)}</dd></div>
      <div><dt>Price</dt><dd>{priceFactText(compat.price_source, compat.operator_input_per_million, compat.operator_output_per_million, compat.operator_cached_input_per_million)}</dd></div>
    </dl>
    <CompatPriceSetting client={client} accountID={accountID} compat={compat} open={priceOpen} onOpenChange={onPriceOpen} onSaved={onProbed} />
    <CompatDialectTable dialect={compat.dialect} caption="Dialect Gormlin holds for this host" />
    {dialectAllUnknown(compat.dialect) && !report && <p className="providerAccounts__meta">No stored dialect observations.</p>}
    {!open && <button type="button" onClick={() => setOpen(true)}>Probe this host</button>}
    {open && <form className="compatHost__probe" aria-label="Probe this host" onSubmit={(e) => { e.preventDefault(); void probe(); }}>
      <label htmlFor={`${id}-model`}>Model id to probe with</label>
      <input id={`${id}-model`} type="text" list={`${id}-models`} value={model} spellCheck={false} disabled={active} onChange={(e) => setModel(e.target.value)} />
      <datalist id={`${id}-models`}>{models.map((m) => <option key={m} value={m} />)}</datalist>
      <p className="providerAccounts__meta">Sends a small chat request, with one retry if the host rejects the token-limit parameter. Each request may incur usage charges.</p>
      <div className="providerAccounts__actions">
        <button type="submit" className="providerAccounts__primary" disabled={active || model.trim() === ''}>{active ? 'Probe pending' : 'Run probe'}</button>
        <button type="button" onClick={() => setOpen(false)}>Close</button>
      </div>
    </form>}
    {active && !report && <p className="providerAccounts__meta" role="status">Checking this probe’s exact command status. Another probe is not sent while this one is pending.</p>}
    {hasCommand && <button type="button" onClick={refreshStatus}>Refresh probe status</button>}
    {error && <p className="providerAccounts__cause" role="alert"><StatusIndicator state={stateFor('failed')} />{error}</p>}
    {report && <CompatProbeResult report={report} />}
  </section>;
}
