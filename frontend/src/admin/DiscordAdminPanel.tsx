import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import './discordAdminPanel.css';

function observedSessionText(value: string | null | undefined): string {
  if (!value) return 'No session observation';
  const observed = Date.parse(value);
  if (!Number.isFinite(observed) || new Date(observed).getUTCFullYear() <= 1) {
    return 'No session observation';
  }
  return value;
}

export function DiscordAdminPanel({ client }: { readonly client: HostClient }) {
  const [settings, setSettings] = useState<Awaited<ReturnType<HostClient['readDiscordAdmin']>> | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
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
      const copy = await client.rerouteDiscordDelivery(deliveryId);
      setStatus(`Retained delivery rerouted as ${copy.delivery_id}; the original destination and receipt remain in history.`);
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
      setStatus(`${receipt.outcome}: ${receipt.message}`);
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
      <dl><dt>Connection</dt><dd>{settings.connection_state}</dd><dt>Configured</dt><dd>{settings.configured ? 'Yes' : 'No'}</dd>
        <dt>Bot identity</dt><dd>{settings.bot_id || 'Not observed'}</dd>
        <dt>Credential generation</dt><dd>{settings.credential_generation ?? 'Not configured'}</dd>
        <dt>Observed</dt><dd>{observedSessionText(settings.observed_at)}</dd></dl>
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
      <p className="adminRuntime__help" title="Pending, interrupted, failed, delivered, and rerouted projections retain their exact bot, user, and DM destination. Reroute creates a new intent for the currently authenticated destination; it never edits the old one. An interrupted result can already exist remotely.">Reroute sends the retained output again as a new delivery.</p>
      {historyError && <p role="alert" className="adminRuntime__notice"><CodedMessage text={historyError} /></p>}
      {!history && !historyError && <p role="status" className="adminRuntime__notice">Reading retained delivery history…</p>}
      {history && history.items.length === 0 && <p className="adminRuntime__help">No Discord delivery receipts are recorded.</p>}
      {history?.items.map(({ delivery, attempts }) => <details key={delivery.delivery_id} className="adminRuntime__subcard">
        <summary>{delivery.status} · conversation {delivery.conversation_id} · sequence {delivery.sequence} · {delivery.updated_at || delivery.created_at || 'time unavailable'}</summary>
        <dl><dt>Destination</dt><dd>Bot {delivery.destination.bot_id}; user {delivery.destination.operator_id}; DM {delivery.destination.dm_channel_id}</dd>
          <dt>Binding / config</dt><dd>{delivery.destination.binding_revision} / {delivery.destination.config_revision}</dd>
          <dt>Known Discord messages</dt><dd>{delivery.remote_message_ids.length ? delivery.remote_message_ids.join(', ') : 'None observed'}</dd>
          <dt>Projection</dt><dd>{delivery.chunks.length} retained chunks{delivery.chunks.some((chunk) => (chunk.attachments ?? []).length > 0) && <ul>{delivery.chunks.flatMap((chunk) => chunk.attachments ?? []).map((file, index) => <li key={`${file.filename}-${index}`}>{file.filename || 'Attachment'} · {file.media_type || 'media type unknown'} · {file.size} bytes</li>)}</ul>}</dd>
          <dt>Cause</dt><dd>{delivery.cause || 'No failure cause recorded'}</dd>
          <dt>Attempts</dt><dd>{attempts.length === 0 ? 'None recorded' : attempts.map((attempt) => `${attempt.status} (${attempt.started_at}; config ${attempt.observed_config_revision}, credential ${attempt.credential_generation})${attempt.remote_message_ids.length ? `; messages ${attempt.remote_message_ids.join(', ')}` : ''}${attempt.cause ? `; ${attempt.cause}` : ''}`).join(' · ')}</dd></dl>
        {(delivery.status === 'pending' || delivery.status === 'interrupted' || delivery.status === 'failed') && <button type="button" disabled={busy || !settings?.configured || settings.connection_state !== 'connected'} onClick={() => void reroute(delivery.delivery_id)}>
          Reroute exact retained output
        </button>}
      </details>)}
      {history?.next_before_delivery_id && <button type="button" onClick={() => void refreshHistory(true)} disabled={historyBusy}>{historyBusy ? 'Loading…' : 'Older receipts'}</button>}
      {status && <p className="adminRuntime__status" role="status">{status}</p>}
    </section>
  </div>;
}
