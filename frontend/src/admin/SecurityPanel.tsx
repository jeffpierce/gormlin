import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { securityPosition, type SecurityPosition } from '../bridge/securityClient';
import { adminErrorText } from './adminErrorText';
import { SecurityAgents } from './SecurityAgents';
import { SecurityGrants } from './SecurityGrants';
import { SecurityRules } from './SecurityRules';
import { SecurityRuntime } from './SecurityRuntime';
import { SecuritySitePermissions } from './SecuritySitePermissions';
import './security.css';

interface Props {
  readonly client: HostClient;
  readonly config: ConfigView | null;
  readonly reload: () => Promise<void>;
}

/** Admin's one place to see and set every security position: rules, live conversation grants, and per-agent sandbox and egress. Saving applies live as one config revision with a receipt. */
export function SecurityPanel({ client, config, reload }: Props) {
  const [draft, setDraft] = useState<SecurityPosition | null>(null);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  // The saved position the draft was last matched against. The page shares one config read with
  // other cards, so a reload they cause replaces the draft only when it holds no unsaved edit.
  const base = useRef<string | null>(null);
  useEffect(() => {
    if (!config) return;
    const saved = securityPosition(config.security);
    const previous = base.current;
    base.current = JSON.stringify(saved);
    setDraft((current) => current === null || JSON.stringify(current) === previous ? saved : current);
  }, [config]);
  if (!config || !draft) return <div className="adminRuntime__card"><h2>Security</h2><p className="adminRuntime__help">Reading security settings…</p></div>;
  const dirty = JSON.stringify(draft) !== JSON.stringify(securityPosition(config.security));
  const save = async () => {
    setBusy(true); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { security: draft } });
      if (receipt.outcome !== 'applied') { setStatus(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      // The draft is now what is saved, so the reload replaces it with the host's readback.
      base.current = JSON.stringify(draft);
      setStatus(receipt.resulting_revision === null ? receipt.message : `Security settings applied as revision ${receipt.resulting_revision} (command ${receipt.command_id}).`); await reload();
    } catch (cause) { setStatus(adminErrorText(cause, 'Security settings could not be saved.')); }
    finally { setBusy(false); }
  };
  const agentIds = config.standing_agents.map((agent) => agent.standing_agent_id);
  return <div className="securityPanel">
    <h2 className="securityPanel__heading">Security</h2>
    <datalist id="securityPanel-agents"><option value="*" />{agentIds.map((id) => <option key={id} value={id} />)}</datalist>
    <SecurityRules rules={draft.permissions} disabled={busy} onChange={(permissions) => setDraft({ ...draft, permissions })} />
    <SecurityGrants client={client} />
    <SecurityRuntime client={client} />
    <SecuritySitePermissions client={client} rules={config.page_permissions} revision={config.revision} reload={reload} />
    <SecurityAgents sandboxes={draft.sandboxes} egress={draft.egress} disabled={busy} onSandboxes={(sandboxes) => setDraft({ ...draft, sandboxes })} onEgress={(egress) => setDraft({ ...draft, egress })} />
    <div className="adminRuntime__card securityPanel__card">
      <button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save security settings</button>
      {dirty && <button type="button" onClick={() => { setDraft(securityPosition(config.security)); setStatus(null); }} disabled={busy}>Discard changes</button>}
      {status && <p role="status" className="adminRuntime__status">{status}</p>}
    </div>
  </div>;
}
