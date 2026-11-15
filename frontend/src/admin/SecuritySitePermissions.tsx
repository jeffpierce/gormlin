import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PagePermissionRule } from '../bridge/securityClient';
import { adminErrorText } from './adminErrorText';
import { permissionLabel, permissionRuleNote, securePermissionScopeNote } from '../browser/browserPageAccessState';

interface Props {
  readonly client: HostClient;
  readonly rules: readonly PagePermissionRule[];
  readonly revision: number;
  readonly reload: () => Promise<void>;
}

const decisionText = (decision: string): string => decision === 'allow' ? 'Allowed' : decision === 'block' ? 'Blocked' : `Unreadable (${decision})`;

/** Stored ordinary-browsing decisions. Forget removes a choice as its own config revision; native effects remain separate. */
export function SecuritySitePermissions({ client, rules, revision, reload }: Props) {
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const forget = async (rule: PagePermissionRule) => {
    setBusy(true); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: revision, patch: { page_permission: { origin: rule.origin, permission: rule.permission } } });
      if (receipt.outcome !== 'applied') { setStatus(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      setStatus(`Forgot ${permissionLabel(rule.permission)} for ${rule.origin} (revision ${receipt.resulting_revision ?? 'unchanged'}).`); await reload();
    } catch (cause) { setStatus(adminErrorText(cause, 'The site permission could not be forgotten.')); }
    finally { setBusy(false); }
  };
  return <div className="adminRuntime__card securityPanel__card">
    <h2>Site permissions</h2>
    <p className="adminRuntime__help">Saved choices for ordinary browsing. Forget removes a remembered decision for future requests; it does not undo an earlier effect. {securePermissionScopeNote}</p>
    {rules.length === 0 ? <p className="adminRuntime__help">No saved site permissions.</p> : <table className="securityPanel__table"><thead><tr><th>Site</th><th>Permission</th><th>Decision</th><th><span className="securityPanel__sr">Forget</span></th></tr></thead><tbody>
      {rules.map((rule, index) => <tr key={`${rule.origin}|${rule.permission}|${index}`}><td><code>{rule.origin}</code></td><td><code>{rule.permission}</code>{permissionRuleNote(rule) && <p>{permissionRuleNote(rule)}</p>}</td><td>{permissionRuleNote(rule) ? 'Inactive' : decisionText(rule.decision)}</td>
        <td><button type="button" disabled={busy} aria-label={`Forget ${rule.permission} for ${rule.origin}`} onClick={() => void forget(rule)}>Forget</button></td></tr>)}
    </tbody></table>}
    {status && <p role="status" className="adminRuntime__status">{status}</p>}
  </div>;
}
