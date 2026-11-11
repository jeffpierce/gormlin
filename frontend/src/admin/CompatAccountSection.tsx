import { useId, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { CompatRouteView, CompatProbeReport } from '../bridge/generated/providers.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { adminErrorText } from './adminErrorText';
import { CompatDialectTable } from './CompatDialectTable';
import { CompatProbeResult } from './CompatProbeResult';
import { baseURLHost, dialectAllUnknown, priceSourceWord } from './compatHostWords';

/** Host facts, the stored dialect, and the Probe this host control for one OpenAI-compatible account. */
export function CompatAccountSection({ client, accountID, compat, models, onProbed }: {
  readonly client: HostClient; readonly accountID: string; readonly compat: CompatRouteView;
  readonly models: readonly string[]; readonly onProbed: () => Promise<unknown>;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [model, setModel] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<CompatProbeReport | null>(null);
  const probe = async () => {
    if (busy || model.trim() === '') return;
    setBusy(true); setError(null);
    try {
      const reply = await client.updateProviderAccount({ accountID, action: 'probe', model: model.trim() });
      setReport(reply.probe ?? null);
      await onProbed();
    } catch (cause) { setError(adminErrorText(cause, 'The probe was not completed.')); }
    finally { setBusy(false); }
  };
  return <section className="compatHost__account" aria-label={`${compat.display_name} host details`}>
    <dl className="compatHost__facts">
      <div><dt>Host</dt><dd>{compat.display_name}</dd></div>
      <div><dt>Base URL host</dt><dd>{baseURLHost(compat.base_url)}</dd></div>
      <div><dt>Price</dt><dd>{priceSourceWord(compat.price_source)}</dd></div>
    </dl>
    <CompatDialectTable dialect={compat.dialect} caption="Dialect Gormlin holds for this host" />
    {dialectAllUnknown(compat.dialect) && !report && <p className="providerAccounts__meta">Not probed yet.</p>}
    {!open && <button type="button" onClick={() => setOpen(true)}>Probe this host</button>}
    {open && <form className="compatHost__probe" aria-label="Probe this host" onSubmit={(e) => { e.preventDefault(); void probe(); }}>
      <label htmlFor={`${id}-model`}>Model id to probe with</label>
      <input id={`${id}-model`} type="text" list={`${id}-models`} value={model} spellCheck={false} disabled={busy} onChange={(e) => setModel(e.target.value)} />
      <datalist id={`${id}-models`}>{models.map((m) => <option key={m} value={m} />)}</datalist>
      <p className="providerAccounts__meta" title="Sends one tiny request to the host. It may cost a fraction of a cent.">Sends one tiny request. It may cost a fraction of a cent.</p>
      <div className="providerAccounts__actions">
        <button type="submit" className="providerAccounts__primary" disabled={busy || model.trim() === ''}>{busy ? 'Probing' : 'Run probe'}</button>
        <button type="button" disabled={busy} onClick={() => setOpen(false)}>Close</button>
      </div>
    </form>}
    {error && <p className="providerAccounts__cause" role="alert"><StatusIndicator state={stateFor('failed')} />{error}</p>}
    {report && <CompatProbeResult report={report} />}
  </section>;
}
