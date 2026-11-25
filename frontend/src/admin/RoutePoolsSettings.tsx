import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopologyObservation } from './providerTopologyObservation';
import { ROUTE_POOLS_CHANGED, type RoutePool, type RoutePoolMember } from '../bridge/routePoolsClient';
import { useComposerModelOptions } from '../shell/useComposerModelOptions';
import { poolRouteChoice } from '../bridge/routeModelChoiceClient';
import type { ConfigItemOp } from '../bridge/generated/common.gen';
import { adminErrorText } from './adminErrorText';
import { errorCodeOf, reportConfigItemSave } from './configItemSaveEvent';
import { RoutePoolMemberRow } from './RoutePoolMemberRow';
import { routePoolRules } from './routePoolRules';
import { RoutePoolsDecisionModel } from './RoutePoolsDecisionModel';
import { RoutePoolsVendorOrder } from './RoutePoolsVendorOrder';
import './RoutePoolsSettings.css';

const blankPool = (): RoutePool => ({ pool_id: '', name: '', members: [] });
const blankMember = (): RoutePoolMember => ({ route_model: poolRouteChoice(''), effort: 'auto', level: null });

export function RoutePoolsSettings({ client, topology }: { readonly client: HostClient; readonly topology: ProviderTopologyObservation }) {
  const picker = useComposerModelOptions(client, topology, topology.refresh, null, async () => null, null, null, false);
  const [pools, setPools] = useState<readonly RoutePool[]>([]);
  const [draft, setDraft] = useState<RoutePool | null>(null);
  const [busy, setBusy] = useState(false); const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false);
  const apply = (next: readonly RoutePool[], message: string) => { setPools(next); setStatus(message); window.dispatchEvent(new Event(ROUTE_POOLS_CHANGED)); };
  const run = async (work: () => Promise<void>) => {
    setBusy(true); setError(null); setStatus(null);
    try { await work(); } catch (cause) { if (mounted.current) setError(adminErrorText(cause, 'The route pool request failed.')); } finally { if (mounted.current) setBusy(false); }
  };
  useEffect(() => {
    mounted.current = true;
    void run(async () => { const list = await client.routePoolsList(); if (mounted.current) setPools(list); });
    void picker.load();
    return () => { mounted.current = false; };
  }, [client]);
  // Member choices come from this list; when it fails, the editor says why instead of offering only "Choose a model".
  // A failed topology read is reported by its owner as topology.error, which this line shows.
  const modelListCause = picker.error || picker.inventoryRefreshNotice || (topology.view ? '' : topology.error ?? '');
  const refreshModels = async () => { if (topology.view) await picker.load(); else await topology.refresh().catch(() => undefined); };
  const setMembers = (members: RoutePoolMember[]) => draft && setDraft({ ...draft, members });
  // Each pool saves or deletes on its own and the host answers with its saved list; every outcome is logged as admin.config_item.save.
  const logged = async <T,>(op: ConfigItemOp, itemId: string, work: () => Promise<T>): Promise<T> => {
    const startedAt = performance.now();
    try { const out = await work(); reportConfigItemSave(client, { kind: 'route_pool', op, itemId, outcome: 'applied', startedAt }); return out; }
    catch (cause) {
      reportConfigItemSave(client, { kind: 'route_pool', op, itemId, outcome: 'failed', startedAt, errorCode: errorCodeOf(cause), cause: adminErrorText(cause, 'no answer') });
      throw cause;
    }
  };
  const save = () => draft && run(async () => {
    const list = await logged(draft.pool_id ? 'edit' : 'add', draft.pool_id || draft.name, () => client.routePoolSave(draft));
    if (mounted.current) { apply(list, `Saved pool "${draft.name}".`); setDraft(null); }
  });
  const remove = (pool: RoutePool) => run(async () => {
    const list = await logged('remove', pool.pool_id, () => client.routePoolDelete(pool.pool_id));
    if (mounted.current) {
      apply(list, `Deleted pool "${pool.name}". Chats and agents that still name it fail at the next message with a clear cause until you pick another model.`);
      if (draft?.pool_id === pool.pool_id) setDraft(null);
    }
  });
  const move = (index: number, delta: -1 | 1) => {
    if (!draft) return;
    const to = index + delta;
    if (to < 0 || to >= draft.members.length) return;
    const next = [...draft.members];
    [next[index], next[to]] = [next[to], next[index]];
    setMembers(next);
  };
  return <section className="routePools" aria-labelledby="route-pools-heading">
    <header><h2 id="route-pools-heading">Route pools</h2><p title="A pool is a named list of exact models. Pick it like a model in the chat model menu or as the global default, or name it as an agent's model with pool:NAME. For each message a local decision model picks the level, as below.">A pool is a named list of exact models.</p></header>
    <details className="routePools__rules"><summary>How pools choose</summary><ul aria-label="How a member is picked">{routePoolRules.map((rule) => <li key={rule.short} title={rule.detail}>{rule.short}</li>)}</ul></details>
    <RoutePoolsDecisionModel client={client} />
    <RoutePoolsVendorOrder client={client} />
    {pools.length === 0 && !draft && <p className="routePools__help">No pools yet.</p>}
    <div className="routePools__list">{pools.filter((pool) => pool.pool_id !== draft?.pool_id).map((pool) => <article key={pool.pool_id} className="routePools__pool">
      <header><h3>{pool.name}</h3><button type="button" disabled={busy} onClick={() => setDraft(structuredClone(pool))}>Edit</button><button type="button" disabled={busy} onClick={() => void remove(pool)}>Delete</button></header>
      <p className="routePools__help">{pool.members.length} member{pool.members.length === 1 ? '' : 's'}: {pool.members.map((m) => `${m.level ?? '?'} ${m.route_model.vendor_model_id}`).join(' · ')}. {pool.on_failure === 'next' ? 'On failure, tries the next member.' : 'On failure, the turn fails.'}</p>
    </article>)}</div>
    {draft && <article className="routePools__pool" aria-label="Pool editor">
      <header><h3>{draft.pool_id ? 'Edit pool' : 'New pool'}</h3></header>
      {picker.loading ? <p className="routePools__help" role="status">Listing models…</p>
        : modelListCause && <p className="routePools__error" role="alert"><CodedMessage text={modelListCause} /> <button type="button" onClick={() => void refreshModels()}>Refresh models</button></p>}
      <div className="routePools__fields">
        <label>Pool name<input disabled={busy} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
        <label className="routePools__check"><input type="checkbox" disabled={busy} checked={draft.on_failure === 'next'} onChange={(event) => setDraft({ ...draft, on_failure: event.target.checked ? 'next' : undefined })} />On failure, try the next member (every use is reported)</label>
      </div>
      {draft.members.map((member, index) => <RoutePoolMemberRow key={index} index={index} member={member} options={picker.options} disabled={busy}
        onChange={(next) => setMembers(draft.members.map((item, at) => at === index ? next : item))}
        onMove={(delta) => move(index, delta)} onRemove={() => setMembers(draft.members.filter((_, at) => at !== index))} />)}
      <div className="routePools__actions"><button type="button" disabled={busy || draft.members.length >= 16} onClick={() => setMembers([...draft.members, blankMember()])}>Add member</button>
        <button type="button" disabled={busy} onClick={() => setDraft(null)}>Cancel</button>
        <button className="routePools__primary" type="button" disabled={busy} onClick={() => void save()}>{busy ? 'Saving…' : 'Save pool'}</button></div>
    </article>}
    {!draft && <div className="routePools__actions"><button type="button" disabled={busy} onClick={() => setDraft(blankPool())}>New pool</button></div>}
    {error && <p className="routePools__error" role="alert"><CodedMessage text={error} /></p>}{status && <p role="status">{status}</p>}
  </section>;
}
