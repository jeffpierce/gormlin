import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { securityPosition, type AgentSandbox, type SecurityPosition } from '../bridge/securityClient';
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

interface SecurityDraft {
  /** Editable security position; the arrays are always present in Admin. */
  readonly position: SecurityPosition;
  /** The saved position (JSON) this draft was started from, sent as security_base and compared on readback. */
  readonly base: string;
}

function draftOf(config: ConfigView): SecurityDraft {
  const position = securityPosition(config.security);
  return { position, base: JSON.stringify(position) };
}

// Compare what was sent with the host readback: fill lists the wire omits (empty
// fields) and drop the host-only folder fields (real_path, later_paths) that the
// host fills in on save but the editor never sends.
function canonical(position: SecurityPosition): string {
  return JSON.stringify({
    permissions: position.permissions.map((rule) => ({ subject: rule.subject, agent: rule.agent, scope: rule.scope, level: rule.level })),
    sandboxes: position.sandboxes.map((row) => ({ agent: row.agent, mode: row.mode, image: row.mode === 'container' ? (row.image ?? '') : '' })),
    egress: position.egress.map((row) => ({ agent: row.agent, mode: row.mode, allow: row.mode === 'allowlist' ? (row.allow ?? []) : [] })),
  });
}

/** Admin's one place to see and set every security position: rules, live conversation grants, and per-agent sandbox and egress. Saving applies live as one config revision with a receipt. */
export function SecurityPanel({ client, config, reload }: Props) {
  const [edit, setEdit] = useState<SecurityDraft | null>(null);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const [sandboxStatus, setSandboxStatus] = useState<string | null>(null);
  // The newest saved configuration seen, from the parent read or a save readback.
  // An older parent observation never replaces it.
  const [saved, setSaved] = useState<ConfigView | null>(null);
  useEffect(() => {
    if (config) setSaved((current) => current !== null && config.revision < current.revision ? current : config);
  }, [config]);
  // Refresh clean drafts only: edited values and the saved position they started from
  // travel together until explicit discard or a confirmed save.
  useEffect(() => {
    if (saved) setEdit((current) => current === null || JSON.stringify(current.position) === current.base ? draftOf(saved) : current);
  }, [saved]);
  if (!config || !saved || !edit) return <div className="adminRuntime__card"><h2>Security</h2><p className="adminRuntime__help">Reading security settings…</p></div>;
  const draft = edit.position;
  const dirty = JSON.stringify(draft) !== edit.base;
  // Compares the saved security position itself, so an unrelated settings change does not raise the notice.
  const changedBase = JSON.stringify(securityPosition(saved.security)) !== edit.base;
  const basePosition = JSON.parse(edit.base) as SecurityPosition;
  const setDraft = (position: SecurityPosition) => { setEdit({ ...edit, position }); setStatus(null); setSandboxStatus(null); };
  // Applies one security section replacement based on the position this draft started from.
  // True only after an applied receipt, no consumer errors and a fresh readback that matches.
  const applySecurity = async (next: SecurityPosition, note: (text: string) => void, okText: string): Promise<boolean> => {
    setBusy(true); setStatus(null); setSandboxStatus(null);
    try {
      if (changedBase) { note('Saved security settings changed while you were editing; nothing was saved. Discard changes to use them.'); return false; }
      const receipt = await client.applyConfig({ patch: { security: next, security_base: basePosition } });
      if (receipt.outcome !== 'applied') { note(receipt.message || receipt.outcome); return false; }
      const fresh = await client.readConfig();
      const floor = receipt.resulting_revision ?? receipt.observed_revision;
      const problem = receipt.consumer_errors.length > 0 ? `a consumer failed: ${receipt.consumer_errors.join('; ')}`
        : fresh.revision < floor ? `the readback (revision ${fresh.revision}) is older than the change (revision ${floor})`
        : canonical(securityPosition(fresh.security)) !== canonical(next) ? 'the readback does not match what was sent' : null;
      if (problem !== null) { note(`Applied, but ${problem}; check the saved settings.`); await reload(); return false; }
      setSaved((current) => current !== null && fresh.revision < current.revision ? current : fresh);
      setEdit((current) => current !== edit ? current : draftOf(fresh));
      note(okText); await reload();
      return true;
    } catch (cause) { note(adminErrorText(cause, 'Security settings could not be saved.')); return false; }
    finally { setBusy(false); }
  };
  const save = () => applySecurity(draft, setStatus, 'Security settings saved, applied and read back.');
  // Sandbox rows apply at once and never carry the other pending edits (the controls are off while any exist).
  const saveSandboxes = (sandboxes: readonly AgentSandbox[]) => applySecurity({ ...basePosition, sandboxes }, setSandboxStatus,
    sandboxes.length < draft.sandboxes.length ? 'Sandbox override removed and read back.' : 'Sandbox override saved and read back.');
  const discard = () => { setEdit(draftOf(saved)); setStatus(null); setSandboxStatus(null); };
  const agentIds = config.standing_agents.map((agent) => agent.standing_agent_id);
  return <div className="securityPanel">
    <h2 className="securityPanel__heading">Security</h2>
    <datalist id="securityPanel-agents"><option value="*" />{agentIds.map((id) => <option key={id} value={id} />)}</datalist>
    <SecurityRules rules={draft.permissions} disabled={busy} onChange={(permissions) => setDraft({ ...draft, permissions })} />
    <SecurityGrants client={client} />
    <SecurityRuntime client={client} />
    <SecuritySitePermissions client={client} rules={config.page_permissions} reload={reload} />
    <SecurityAgents sandboxes={draft.sandboxes} egress={draft.egress} agentIds={agentIds} disabled={busy}
      sandboxDisabled={dirty} sandboxStatus={sandboxStatus}
      onSandboxes={saveSandboxes} onEgress={(egress) => setDraft({ ...draft, egress })} />
    <div className="adminRuntime__card securityPanel__card">
      <button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save security settings</button>
      {dirty && <button type="button" onClick={discard} disabled={busy}>Discard changes</button>}
      {dirty && changedBase && <p className="adminRuntime__notice">Saved security settings changed while you were editing. Save is declined so it will not overwrite them: Discard changes to use the latest saved settings.</p>}
      {status && <p role="status" className="adminRuntime__status">{status}</p>}
    </div>
  </div>;
}
