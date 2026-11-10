import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { MCPServerPatch } from '../bridge/configClient';
import type { MS365Status } from '../bridge/ms365Client';
import { adminErrorText } from './adminErrorText';
import { upsertTeamsServer } from './ms365ServerPatch';
import './MCPServersSettings.css';

const stateText: Record<string, string> = {
  not_installed: 'Not installed', not_configured: 'Not configured', signed_out: 'Signed out',
  signing_in: 'Waiting for the browser sign-in', signed_in: 'Signed in', error: 'Error',
};
const GRAPH_EXTRA = ['User.Read', 'offline_access'];

export function Ms365TeamsPanel({ client }: { readonly client: HostClient }) {
  const [status, setStatus] = useState<MS365Status | null>(null);
  const [clientId, setClientId] = useState(''); const [tenantId, setTenantId] = useState('');
  const [busy, setBusy] = useState(false); const [note, setNote] = useState<string | null>(null); const [error, setError] = useState<string | null>(null);
  const mounted = useRef(false); const filled = useRef(false);
  const adopt = (next: MS365Status) => {
    setStatus(next);
    if (!filled.current && next.client_id) { filled.current = true; setClientId(next.client_id); setTenantId(next.tenant_id); }
  };
  const fail = (cause: unknown) => { if (mounted.current) setError(adminErrorText(cause, 'Microsoft 365 MCP operation failed.')); };
  const refresh = async () => { try { const next = await client.ms365Status(); if (mounted.current) adopt(next); } catch (cause) { fail(cause); } };
  useEffect(() => { mounted.current = true; void refresh(); return () => { mounted.current = false; }; }, [client]);
  useEffect(() => {
    if (status?.state !== 'signing_in') { setNote((current) => (current?.startsWith('Your system browser') ? null : current)); return undefined; }
    const timer = window.setInterval(() => void refresh(), 3000);
    return () => window.clearInterval(timer);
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
  const configure = () => run('Installing the pinned server and saving the MCP entry...', async () => {
    const next = await client.ms365Action({ action: 'configure', client_id: clientId.trim(), tenant_id: tenantId.trim() });
    adopt(next);
    await saveServer(next.server);
    setNote('Installed and saved as the "ms365" MCP server. Sign in next.');
  });
  const act = (action: 'sign_in' | 'sign_out' | 'verify', label: string) => run(label, async () => {
    const next = await client.ms365Action({ action });
    adopt(next);
    if (action === 'verify' && next.state === 'signed_in') { await client.mcpControl({ action: 'reconnect', server_name: 'ms365' }); }
    setNote(action === 'sign_in' ? 'Your system browser opens for the Microsoft sign-in; finish it there.' : null);
  });
  const state = status?.state ?? 'not_installed';
  const ready = Boolean(status?.installed && status.client_id);
  const scopes = [...(status?.scopes ?? []), ...GRAPH_EXTRA];
  return <section className="mcpServers" aria-labelledby="ms365-heading">
    <header><h2 id="ms365-heading">Microsoft 365</h2>
      <p>Runs a pinned release of the open-source ms-365-mcp-server as a sandboxed MCP server named "ms365" with its whole work-account tool set: mail, calendar, files, Teams and the rest of Microsoft 365, reading and writing. You sign in once in your system browser. The server keeps its own encrypted token cache next to the Gormlin data folder; Gormlin never reads or logs tokens.</p></header>
    <details><summary>Tenant admin checklist (one time)</summary>
      <ol className="mcpServers__help">
        <li>Microsoft Entra admin center, App registrations, New registration: name it Gormlin, accounts in this organizational directory only.</li>
        <li>Authentication, Add a platform, Mobile and desktop applications: add the redirect URI http://localhost, and turn on Allow public client flows.</li>
        <li>API permissions, Microsoft Graph, Delegated permissions: {scopes.join(', ')}. Then Grant admin consent for the tenant. These permissions let your agents read and change mail, calendar, files and Teams messages as you.</li>
        <li>Enterprise applications, Gormlin, Properties: set Assignment required to Yes. Users and groups: assign the same Entra group that the ChatGPT Teams connector uses.</li>
        <li>Copy the Application (client) ID and the Directory (tenant) ID into the fields below. Neither is a secret.</li>
      </ol></details>
    <div className="mcpServers__fields">
      <label>Application (client) ID<input disabled={busy} value={clientId} placeholder="00000000-0000-0000-0000-000000000000" onChange={(event) => setClientId(event.target.value)} /></label>
      <label>Directory (tenant) ID, domain, or organizations<input disabled={busy} value={tenantId} placeholder="organizations" onChange={(event) => setTenantId(event.target.value)} /></label>
    </div>
    <div className="mcpServers__runtime"><strong>{stateText[state] ?? state}{status?.account ? ` as ${status.account}` : ''}</strong>
      <span>{status ? `Server ${status.version}${status.installed ? ' installed' : ' not installed'} · token cache folder ${status.cache_dir || 'not created yet'}` : 'Reading status...'}</span>
      {status?.cause && <span role="alert" className="mcpServers__error">{status.cause}</span>}</div>
    <div className="mcpServers__actions">
      <button disabled={busy || clientId.trim() === '' || state === 'signing_in'} type="button" className="mcpServers__primary" onClick={() => void configure()}>{status?.installed ? 'Save IDs' : 'Install and configure'}</button>
      <button disabled={busy || !ready || state === 'signing_in' || state === 'signed_in'} type="button" onClick={() => void act('sign_in', 'Starting the browser sign-in...')}>Sign in</button>
      <button disabled={busy || !ready} type="button" onClick={() => void act('sign_out', 'Signing out...')}>{state === 'signing_in' ? 'Cancel sign-in' : 'Sign out'}</button>
      <button disabled={busy || !ready || state === 'signing_in'} type="button" onClick={() => void act('verify', 'Checking the sign-in...')}>Check sign-in</button>
    </div>
    {error && <p role="alert" className="mcpServers__error"><CodedMessage text={error} /></p>}{note && <p role="status">{note}</p>}
  </section>;
}
