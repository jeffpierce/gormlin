import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import { adminTime } from './adminTime';
import './discordAdminPanel.css';
import { createPushedReadController, ReadInvalidated, throwReadFailures, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';

const CONNECTION_WORDS: Readonly<Record<string, string>> = {
  disconnected: 'Not connected', connecting: 'Connecting', connected: 'Connected', reconnecting: 'Reconnecting',
  failed: 'Connection failed', credential_unavailable: 'Bot token unavailable',
};
const DELIVERY_WORDS: Readonly<Record<string, string>> = {
  pending: 'Waiting to send', sending: 'Sending', delivered: 'Delivered', failed: 'Failed',
  interrupted: 'Interrupted; it may have arrived', rerouted: 'Replacement queued',
};

function observedSessionText(value: string | null | undefined): string {
  if (!value) return 'No connection reported yet';
  const observed = Date.parse(value);
  if (!Number.isFinite(observed) || new Date(observed).getUTCFullYear() <= 1) {
    return 'No connection reported yet';
  }
  return adminTime(value);
}

export function DiscordAdminPanel({ client, visible = true }: { readonly client: HostClient; readonly visible?: boolean }) {
  const [settings, setSettings] = useState<Awaited<ReturnType<HostClient['readDiscordAdmin']>> | null>(null);
  const [commandError, setCommandError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [rerouteChoice, setRerouteChoice] = useState<string | null>(null);
  const [operator, setOperator] = useState('');
  const [channel, setChannel] = useState('');
  const [token, setToken] = useState('');
  const [enabled, setEnabled] = useState(false);
  const [history, setHistory] = useState<Awaited<ReturnType<HostClient['readDiscordDeliveryHistory']>> | null>(null);
  const [historyError, setHistoryError] = useState<string | null>(null);
  const [historyBusy, setHistoryBusy] = useState(false);
  const historyCursor = useRef<string | undefined>(undefined);

  const queue = useRef<PushedReadController | null>(null);
  const identity = useRef({ client, visible });
  identity.current = { client, visible };
  const edits = useRef(0);
  const dirty = useRef(false);
  const baseRevision = useRef<number | undefined>(undefined);
  const pages = useRef<(string | undefined)[]>([undefined]);
  const selection = useRef(0);
  const command = useRef(0);
  const change = () => { edits.current++; dirty.current = true; };

  useLayoutEffect(() => {
    let alive = true;
    const ownerCurrent = () => alive && identity.current.client === client && identity.current.visible && visible;
    const controller = createPushedReadController(client, [], async guard => {
      const selected = selection.current, edit = edits.current;
      const current = () => guard.isCurrent() && selected === selection.current;
      const check = () => { guard.check(); if (!current()) throw new ReadInvalidated(); };
      // These cursors are delivery IDs in the host delivery book (not sequence offsets).
      // Retain displayed page targets; an unavailable cursor must reject, not silently
      // replace the operator's selected history with the first page after restart.
      const results = await Promise.allSettled([
        (async () => {
          try {
            const next = await client.readDiscordAdmin(); check();
            setSettings(old => current() ? next : old);
            if (!dirty.current && edit === edits.current) {
              baseRevision.current = next.revision;
              setOperator(old => current() && edit === edits.current ? next.operator_id : old);
              setChannel(old => current() && edit === edits.current ? next.dm_channel_id : old);
              setEnabled(old => current() && edit === edits.current ? next.enabled : old);
            }
            setError(old => current() ? null : old);
          } catch (cause) {
            if (current()) setError(old => current() ? adminErrorText(cause, 'Discord settings could not be read.') : old);
            throw cause;
          }
        })(),
        (async () => {
          setHistoryBusy(old => current() ? true : old);
          try {
            const items: NonNullable<typeof history>['items'][number][] = [];
            let last: NonNullable<typeof history> | undefined;
            for (const cursor of [...pages.current]) {
              last = await client.readDiscordDeliveryHistory(cursor); check();
              items.push(...last.items);
            }
            check();
            if (last) {
              const next = { ...last, items: [...new Map(items.map(item => [item.delivery.delivery_id, item])).values()] };
              historyCursor.current = last.next_before_delivery_id;
              setHistory(old => current() ? next : old);
            }
            setHistoryError(old => current() ? null : old);
          } catch (cause) {
            if (current()) setHistoryError(old => current() ? adminErrorText(cause, 'Discord delivery history could not be read.') : old);
            throw cause;
          } finally { setHistoryBusy(old => current() ? false : old); }
        })(),
      ]);
      const failures = results.flatMap(result => result.status === 'rejected' ? [result.reason] : []);
      if (failures.length) {
        // Original errors go to the caller/UI only; diagnostic fields never carry tokens or bodies.
        void client.uiEvent({ level: 'warn', event: 'admin.discord.read_failed', surface: 'admin',
          fields: { reader: 'admin.discord', epoch: guard.epoch ?? -1, selection: selected,
            cause: current() ? 'required-read-failed' : 'superseded' } }).catch(() => undefined);
      }
      throwReadFailures(failures);
      check();
    }, { initialRead: false, isCurrent: ownerCurrent });
    queue.current = controller;
    if (visible) void controller.refresh().catch(() => undefined);
    return () => { alive = false; controller.dispose(); if (queue.current === controller) queue.current = null; };
  }, [client, visible]);

  useLayoutEffect(() => {
    setBusy(false);
    return () => { command.current++; };
  }, [client]);

  const refresh = useCallback(async () => {
    if (!queue.current) throw new ReadInvalidated();
    await queue.current.refresh();
  }, []);
  const refreshHistory = useCallback(async (append = false) => {
    if (append && historyCursor.current && !pages.current.includes(historyCursor.current)) {
      pages.current = [...pages.current, historyCursor.current];
      selection.current++; queue.current?.invalidate();
    }
    await refresh();
  }, [refresh]);
  const recover = useCallback(async (epoch: number, context: RecoveryContext) => {
    if (epoch !== context.epoch || !queue.current) throw new ReadInvalidated();
    await queue.current.refresh(context);
  }, []);
  const invalidate = useCallback(() => { queue.current?.invalidate(); }, []);
  usePaneRecoveryReader({ id: 'admin.discord', refresh: recover, invalidate, visible });
  const ordinary = (work: Promise<void>) => { void work.catch(() => undefined); };

  const reroute = async (deliveryId: string) => {
    const attempt = ++command.current;
    const owner = client;
    const current = () => attempt === command.current && identity.current.client === owner;
    setBusy(true);
    setCommandError(null);
    setStatus(null);
    try {
      await client.rerouteDiscordDelivery(deliveryId);
      if (!current()) return;
      setRerouteChoice(old => current() ? null : old);
      setStatus(old => current() ? 'Replacement queued. Delivery is not confirmed yet; the original stays in history.' : old);
      await refreshHistory().catch(() => undefined);
    } catch (cause) {
      if (current()) setCommandError(old => current() ? adminErrorText(cause, 'Discord delivery could not be rerouted.') : old);
    } finally { if (current()) setBusy(old => current() ? false : old); }
  };

  const apply = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!settings) return;
    const attempt = ++command.current;
    const owner = client;
    const current = () => attempt === command.current && identity.current.client === owner;
    setBusy(true);
    setCommandError(null);
    setStatus(null);
    const edit = edits.current;
    try {
      const receipt = await client.applyDiscordAdmin({ expected_revision: baseRevision.current ?? settings.revision,
        enabled, operator_id: operator.trim(), dm_channel_id: channel.trim(),
        ...(token ? { bot_token: token, replace_credential: true } : {}) });
      if (!current()) return;
      baseRevision.current = receipt.revision;
      if (edit === edits.current) {
        dirty.current = false;
        setToken(old => current() && edit === edits.current ? '' : old);
      }
      setStatus(old => current() ? receipt.message : old);
      await refresh().catch(() => undefined);
    } catch (cause) {
      if (current()) setCommandError(old => current() ? adminErrorText(cause, 'Discord settings could not be applied.') : old);
    } finally {
      if (current()) setBusy(old => current() ? false : old);
    }
  };

  return <div className="adminRuntime__card" aria-labelledby="discord-admin-heading">
    <div className="adminRuntime__cardHeader"><h2 id="discord-admin-heading">Discord operator DM</h2>
      <button type="button" onClick={() => ordinary(refresh())} disabled={busy}>Refresh</button></div>
    {commandError && <p role="alert" className="adminRuntime__notice"><CodedMessage text={commandError} /></p>}
    {error && <p role="alert" className="adminRuntime__notice"><CodedMessage text={error} /></p>}
    {!settings && !error && <p role="status" className="adminRuntime__notice">Reading Discord integration stateâ€¦</p>}
    {settings && <>
      <dl><dt>Connection</dt><dd>{CONNECTION_WORDS[settings.connection_state] ?? settings.connection_state}</dd><dt>Bot token saved</dt><dd>{settings.configured ? 'Yes' : 'No'}</dd>
        <dt>Bot user ID</dt><dd>{settings.bot_id || 'Not reported yet'}</dd>
        <dt>Last connection report</dt><dd>{observedSessionText(settings.observed_at)}</dd></dl>
      {settings.cause && <p className="adminRuntime__notice">{settings.cause}</p>}
      <form onSubmit={(event) => void apply(event)}>
        <label className="adminRuntime__field">Bound Discord user ID
          <input value={operator} onChange={(event) => { change(); setOperator(event.target.value); }} autoComplete="off" disabled={busy} /></label>
        <label className="adminRuntime__field">Direct message channel ID
          <input value={channel} onChange={(event) => { change(); setChannel(event.target.value); }} autoComplete="off" disabled={busy} /></label>
        <label className="adminRuntime__field">Bot token {settings.configured ? '(leave blank to keep current)' : ''}
          <input type="password" value={token} onChange={(event) => { change(); setToken(event.target.value); }} autoComplete="new-password" disabled={busy} /></label>
        <label className="adminRuntime__field discordAdmin__enabled"><span><input type="checkbox" checked={enabled} onChange={(event) => { change(); setEnabled(event.target.checked); }} disabled={busy} /> Enable connection</span></label>
        <p className="adminRuntime__help" title="The token is sent directly to the hostâ€™s protected credential store and is never read back. A saved configuration and an observed connected session are shown separately.">The token is saved to the host's store and never read back.</p>
        <button type="submit" disabled={busy}>{busy ? 'Applyingâ€¦' : 'Save Discord settings'}</button>
        {status && <p className="adminRuntime__status" role="status">{status}</p>}
      </form>
    </>}
    <section aria-labelledby="discord-delivery-heading" className="adminRuntime__section">
      <div className="adminRuntime__cardHeader"><h3 id="discord-delivery-heading">Delivery history</h3>
        <button type="button" onClick={() => ordinary(refreshHistory())} disabled={historyBusy}>{historyBusy ? 'Refreshingâ€¦' : 'Refresh history'}</button></div>
      <p className="adminRuntime__help" title="Each delivery keeps the bot, user and direct message it was addressed to. Send again creates a new delivery to the destination saved now; it never edits the old one. An interrupted delivery may already have arrived in Discord.">Send again queues a new copy. Any earlier copy or partial delivery may still be in Discord.</p>
      {historyError && <p role="alert" className="adminRuntime__notice"><CodedMessage text={historyError} /></p>}
      {!history && !historyError && <p role="status" className="adminRuntime__notice">Reading delivery historyâ€¦</p>}
      {history && history.items.length === 0 && <p className="adminRuntime__help">No Discord deliveries yet.</p>}
      {history && history.items.length > 0 && <ul className="adminRuntime__list">{history.items.map(({ delivery, attempts }) => {
        const files = delivery.chunks.flatMap((chunk) => chunk.attachments ?? []);
        return <li key={delivery.delivery_id}>
          <span>{adminTime(delivery.updated_at || delivery.created_at)} Â· {DELIVERY_WORDS[delivery.status] ?? delivery.status} Â· to user {delivery.destination.operator_id}{attempts.length > 1 ? ` Â· ${attempts.length} attempts` : ''}{files.length > 0 ? ` Â· ${files.map((file) => file.filename || 'attachment').join(', ')}` : ''}</span>
          {delivery.cause && <span className="adminRuntime__cause">{delivery.cause}</span>}
          {(delivery.status === 'pending' || delivery.status === 'interrupted' || delivery.status === 'failed') && <button type="button" disabled={busy || !settings?.configured || settings.connection_state !== 'connected'} onClick={() => setRerouteChoice(delivery.delivery_id)}>
            Send again
          </button>}
          {rerouteChoice === delivery.delivery_id && ['pending', 'interrupted', 'failed'].includes(delivery.status) && <div role="group" aria-label="Confirm new Discord delivery">
            <p>The previous request may already have delivered some or all of this reply. Queue a new copy to user {settings?.operator_id} in channel {settings?.dm_channel_id}? This can create duplicate messages.</p>
            <button type="button" disabled={busy || settings?.connection_state !== 'connected'} onClick={() => void reroute(delivery.delivery_id)}>Queue another copy</button>
            <button type="button" disabled={busy} onClick={() => setRerouteChoice(null)}>Cancel</button>
          </div>}
        </li>;
      })}</ul>}
      {history?.next_before_delivery_id && <button type="button" onClick={() => ordinary(refreshHistory(true))} disabled={historyBusy}>{historyBusy ? 'Loadingâ€¦' : 'Older deliveries'}</button>}
      {status && <p className="adminRuntime__status" role="status">{status}</p>}
    </section>
  </div>;
}
