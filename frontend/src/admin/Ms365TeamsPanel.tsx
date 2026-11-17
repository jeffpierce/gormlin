import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { MCPServerPatch } from '../bridge/configClient';
import type { MS365Status } from '../bridge/ms365Client';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { adminErrorText } from './adminErrorText';
import { upsertTeamsServer } from './ms365ServerPatch';
import './MCPServersSettings.css';

const stateText: Record<string, string> = {
  not_installed: 'Not connected', not_configured: 'Not connected', signed_out: 'Signed out',
  signing_in: 'Waiting for the browser sign-in', signed_in: 'Signed in', error: 'Error',
};

/**
 * Microsoft 365 is one sign-in (project lead, 2026-11-10): no application ID, no tenant field, no admin
 * checklist. Sign in installs the pinned server on first use, saves its MCP entry and opens the
 * system browser for SSO with the server's own built-in application.
 */
export function Ms365TeamsPanel({ client }: { readonly client: HostClient }) {
  const [status, setStatus] = useState<MS365Status | null>(null);
  const [busy, setBusy] = useState(false); const [note, setNote] = useState<string | null>(null); const [error, setError] = useState<string | null>(null);
  const mounted = useRef(false);
  const fail = (cause: unknown) => { if (mounted.current) setError(adminErrorText(cause, 'Microsoft 365 MCP operation failed.')); };
  const refresh = async () => { try { const next = await client.ms365Status(); if (mounted.current) setStatus(next); } catch (cause) { fail(cause); } };
  useEffect(() => { mounted.current = true; void refresh(); return () => { mounted.current = false; }; }, [client]);
  // The host pushes ms365 when the browser sign-in settles (signed in, failed or cancelled); the panel reads it then.
  useEffect(() => subscribeStateTopic(client, 'ms365', () => { void refresh(); }), [client]);
  useEffect(() => {
    if (status?.state !== 'signing_in') setNote((current) => (current?.startsWith('Your system browser') ? null : current));
  }, [status?.state]);
  const run = async (label: string, work: () => Promise<void>) => {
    setBusy(true); setError(null); setNote(label);
    try { await work(); } catch (cause) { fail(cause); setNote(null); } finally { if (mounted.current) setBusy(false); }
  };
  const saveServer = async (server: MS365Status['server']) => {
    const view = await client.readConfig();
    const servers: MCPServerPatch[] = upsertTeamsServer(view.mcp_servers, server);
    const receipt = await client.applyConfig({ expected_revision: view.revision, patch: { mcp_servers: servers } });
    if (receipt.outcome !== 'applied') throw new Error(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`);
  };
  const state = status?.state ?? 'not_installed';
  const connected = Boolean(status?.installed) && state !== 'not_configured';
  const signIn = () => run(connected ? 'Starting the browser sign-in...' : 'Installing the Microsoft 365 server, then starting the browser sign-in...', async () => {
    // Every sign-in configures first: it installs on first use and takes the tenant the host resolves.
    const configured = await client.ms365Action({ action: 'configure', client_id: '', tenant_id: '' });
    setStatus(configured);
    await saveServer(configured.server);
    setStatus(await client.ms365Action({ action: 'sign_in' }));
    setNote('Your system browser opens for the Microsoft sign-in; finish it there.');
  });
  const act = (action: 'sign_out' | 'verify', label: string) => run(label, async () => {
    const next = await client.ms365Action({ action });
    setStatus(next);
    if (action === 'verify' && next.state === 'signed_in') { await client.mcpControl({ action: 'reconnect', server_name: 'ms365' }); }
    setNote(null);
  });
  return <section className="mcpServers" aria-labelledby="ms365-heading">
    <header><h2 id="ms365-heading">Microsoft 365</h2>
      <p title="Mail, calendar, files, Teams and the rest of Microsoft 365 for your agents, reading and writing as you. Sign in once in your system browser with your work account. Gormlin never reads or logs tokens.">Agents use your Microsoft 365 account after one sign-in.</p></header>
    <div className="mcpServers__runtime"><strong>{stateText[state] ?? state}{status?.account ? ` as ${status.account}` : ''}</strong>
      {status?.cause && <span role="alert" className="mcpServers__error">{status.cause}</span>}</div>
    <div className="mcpServers__actions">
      <button disabled={busy || state === 'signing_in' || state === 'signed_in'} type="button" className="mcpServers__primary" onClick={() => void signIn()}>Sign in to Microsoft 365</button>
      <button disabled={busy || !connected} type="button" onClick={() => void act('sign_out', 'Signing out...')}>{state === 'signing_in' ? 'Cancel sign-in' : 'Sign out'}</button>
      <button disabled={busy || !connected || state === 'signing_in'} type="button" onClick={() => void act('verify', 'Checking the sign-in...')}>Check sign-in</button>
    </div>
    {error && <p role="alert" className="mcpServers__error"><CodedMessage text={error} /></p>}{note && <p role="status">{note}</p>}
  </section>;
}
