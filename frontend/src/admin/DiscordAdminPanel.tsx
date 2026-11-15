import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import { adminTime } from './adminTime';
import './discordAdminPanel.css';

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

export function DiscordAdminPanel({ client }: { readonly client: HostClient }) {
  const [settings, setSettings] = useState<Awaited<ReturnType<HostClient['readDiscordAdmin']>> | null>(null);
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

  const refreshHistory = useCallback(async (append = false) => {
    setHistoryBusy(true);
    try {
      const page = await client.readDiscordDeliveryHistory(append ? historyCursor.current : undefined);
      setHistory((current) => append && current ? { ...page, items: [...current.items, ...page.items] } : page);
      historyCursor.current = page.next_before_delivery_id;
      setHistoryError(null);
    } catch (cause) {
      setHistoryError(adminErrorText(cause, 'Discord delivery history could not be read.'));
    } finally { setHistoryBusy(false); }
  }, [client]);

  const refresh = useCallback(async () => {
    try {
      const next = await client.readDiscordAdmin();
      setSettings(next);
      setOperator(next.operator_id);
      setChannel(next.dm_channel_id);
      setEnabled(next.enabled);
      setError(null);
    } catch (cause) {
      setError(adminErrorText(cause, 'Discord settings could not be read.'));
    }
  }, [client]);
  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => { void refreshHistory(); }, [refreshHistory]);

  const reroute = async (deliveryId: string) => {
    setBusy(true);
    setStatus(null);
    try {
      await client.rerouteDiscordDelivery(deliveryId);
      setRerouteChoice(null);
      setStatus('Replacement queued. Delivery is not confirmed yet; the original stays in history.');
      await refreshHistory();
    } catch (cause) {
      setHistoryError(adminErrorText(cause, 'Discord delivery could not be rerouted.'));
    } finally { setBusy(false); }
  };

  const apply = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!settings) return;
    setBusy(true);
    setStatus(null);
    setError(null);
    try {
      const receipt = await client.applyDiscordAdmin({ expected_revision: settings.revision,
        enabled, operator_id: operator.trim(), dm_channel_id: channel.trim(),
        ...(token ? { bot_token: token, replace_credential: true } : {}) });
      setToken('');
      setStatus(receipt.message);
      await refresh();
    } catch (cause) {
      setError(adminErrorText(cause, 'Discord settings could not be applied.'));
    } finally {
      setBusy(false);
    }
  };

  return <div className="adminRuntime__card" aria-labelledby="discord-admin-heading">
    <div className="adminRuntime__cardHeader"><h2 id="discord-admin-heading">Discord operator DM</h2>
      <button type="button" onClick={() => void refresh()} disabled={busy}>Refresh</button></div>
    {error && <p role="alert" className="adminRuntime__notice"><CodedMessage text={error} /></p>}
    {!settings && !error && <p role="status" className="adminRuntime__notice">Reading Discord integration state…</p>}
    {settings && <>
      <dl><dt>Connection</dt><dd>{CONNECTION_WORDS[settings.connection_state] ?? settings.connection_state}</dd><dt>Bot token saved</dt><dd>{settings.configured ? 'Yes' : 'No'}</dd>
        <dt>Bot user ID</dt><dd>{settings.bot_id || 'Not reported yet'}</dd>
        <dt>Last connection report</dt><dd>{observedSessionText(settings.observed_at)}</dd></dl>
      {settings.cause && <p className="adminRuntime__notice">{settings.cause}</p>}
      <form onSubmit={(event) => void apply(event)}>
        <label className="adminRuntime__field">Bound Discord user ID
          <input value={operator} onChange={(event) => setOperator(event.target.value)} autoComplete="off" disabled={busy} /></label>
        <label className="adminRuntime__field">Direct message channel ID
          <input value={channel} onChange={(event) => setChannel(event.target.value)} autoComplete="off" disabled={busy} /></label>
        <label className="adminRuntime__field">Bot token {settings.configured ? '(leave blank to keep current)' : ''}
          <input type="password" value={token} onChange={(event) => setToken(event.target.value)} autoComplete="new-password" disabled={busy} /></label>
        <label className="adminRuntime__field discordAdmin__enabled"><span><input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} disabled={busy} /> Enable connection</span></label>
        <p className="adminRuntime__help" title="The token is sent directly to the host’s protected credential store and is never read back. A saved configuration and an observed connected session are shown separately.">The token is saved to the host's store and never read back.</p>
        <button type="submit" disabled={busy}>{busy ? 'Applying…' : 'Save Discord settings'}</button>
        {status && <p className="adminRuntime__status" role="status">{status}</p>}
      </form>
    </>}
    <section aria-labelledby="discord-delivery-heading" className="adminRuntime__section">
      <div className="adminRuntime__cardHeader"><h3 id="discord-delivery-heading">Delivery history</h3>
        <button type="button" onClick={() => void refreshHistory()} disabled={historyBusy}>{historyBusy ? 'Refreshing…' : 'Refresh history'}</button></div>
      <p className="adminRuntime__help" title="Each delivery keeps the bot, user and direct message it was addressed to. Send again creates a new delivery to the destination saved now; it never edits the old one. An interrupted delivery may already have arrived in Discord.">Send again queues a new copy. Any earlier copy or partial delivery may still be in Discord.</p>
      {historyError && <p role="alert" className="adminRuntime__notice"><CodedMessage text={historyError} /></p>}
      {!history && !historyError && <p role="status" className="adminRuntime__notice">Reading delivery history…</p>}
      {history && history.items.length === 0 && <p className="adminRuntime__help">No Discord deliveries yet.</p>}
      {history && history.items.length > 0 && <ul className="adminRuntime__list">{history.items.map(({ delivery, attempts }) => {
        const files = delivery.chunks.flatMap((chunk) => chunk.attachments ?? []);
        return <li key={delivery.delivery_id}>
          <span>{adminTime(delivery.updated_at || delivery.created_at)} · {DELIVERY_WORDS[delivery.status] ?? delivery.status} · to user {delivery.destination.operator_id}{attempts.length > 1 ? ` · ${attempts.length} attempts` : ''}{files.length > 0 ? ` · ${files.map((file) => file.filename || 'attachment').join(', ')}` : ''}</span>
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
      {history?.next_before_delivery_id && <button type="button" onClick={() => void refreshHistory(true)} disabled={historyBusy}>{historyBusy ? 'Loading…' : 'Older deliveries'}</button>}
      {status && <p className="adminRuntime__status" role="status">{status}</p>}
    </section>
  </div>;
}
