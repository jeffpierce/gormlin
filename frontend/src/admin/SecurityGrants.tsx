import { useCallback, useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PermissionGrant } from '../bridge/securityClient';
import { adminErrorText } from './adminErrorText';

/** Live "Allow for this conversation" grants. They are held in memory only and end when Gormlin stops; Revoke ends one now. */
export function SecurityGrants({ client }: { readonly client: HostClient }) {
  const [grants, setGrants] = useState<readonly PermissionGrant[] | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    setBusy(true);
    try { setGrants(await client.permissionGrants()); setStatus(null); }
    catch (cause) { setStatus(adminErrorText(cause, 'Conversation grants could not be read.')); }
    finally { setBusy(false); }
  }, [client]);
  useEffect(() => { void load(); }, [load]);
  const revoke = async (id: string) => {
    setBusy(true);
    try { setGrants(await client.revokePermissionGrant(id)); setStatus('Grant revoked.'); }
    catch (cause) { setStatus(adminErrorText(cause, 'The grant could not be revoked.')); await load(); }
    finally { setBusy(false); }
  };
  return <div className="adminRuntime__card securityPanel__card">
    <div className="adminRuntime__cardHeader"><h2>Conversation grants</h2><button type="button" onClick={() => void load()} disabled={busy}>Refresh</button></div>
    <p className="adminRuntime__help" title={'Granted from an Ask card with "Allow for this conversation". They are never saved and end when Gormlin stops.'}>Held in memory only. They end when Gormlin stops.</p>
    {grants === null ? <p className="adminRuntime__help">Reading grants…</p> : grants.length === 0 ? <p className="adminRuntime__help">No live grants.</p> :
      <ul className="adminRuntime__list">{grants.map((grant) => <li key={grant.id}><strong><code>{grant.subject}</code> on <code>{grant.scope}</code></strong><span>Agent <code>{grant.agent}</code> · conversation <code>{grant.conversation_id}</code> · granted {grant.granted_at}</span><button type="button" disabled={busy} onClick={() => void revoke(grant.id)}>Revoke</button></li>)}</ul>}
    {status && <p role="status" className="adminRuntime__status">{status}</p>}
  </div>;
}
