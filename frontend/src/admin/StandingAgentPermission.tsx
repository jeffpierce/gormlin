import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView, PermissionTier } from '../bridge/configClient';

/** Operator-owned tier settings are saved separately from the agent's Palace text. */
export function StandingAgentPermission({ client, config, agentID, onRefresh, disabled }: {
  readonly client: HostClient; readonly config: ConfigView; readonly agentID: string;
  readonly onRefresh: (config: ConfigView) => void; readonly disabled: boolean;
}) {
  const saved = config.general.standing_agent_permission_tiers?.[agentID] ?? '';
  const [tier, setTier] = useState<PermissionTier | ''>(saved);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState('');
  const [error, setError] = useState('');
  useEffect(() => { setTier(saved); }, [saved]);
  const save = async () => {
    setBusy(true); setStatus(''); setError('');
    try {
      const result = await client.applyConfig({ expected_revision: config.revision,
        patch: { standing_agent_permission_tier: { standing_agent_id: agentID, ...(tier ? { tier } : {}) } } });
      if (result.outcome !== 'applied') throw new Error(result.message);
      const fresh = await client.readConfig();
      onRefresh(fresh);
      if ((fresh.general.standing_agent_permission_tiers?.[agentID] ?? '') !== tier) throw new Error('The setting changed before readback. Reload and review it.');
      if (result.consumer_errors?.length) throw new Error(`Saved, but a consumer failed: ${result.consumer_errors.join('; ')}`);
      setStatus('Permission default saved and read back. Applies to the next turn unless the conversation has its own selection.');
    } catch (reason) { setError(reason instanceof Error ? reason.message : 'Permission default could not be confirmed. Reload before retrying.'); }
    finally { setBusy(false); }
  };
  return <section aria-label="Standing agent permission default">
    <h3>Default access</h3>
    <label>Permission default <select value={tier} disabled={disabled || busy} onChange={(event) => setTier(event.target.value as PermissionTier | '')}>
      <option value="">Inherit Admin ({config.general.default_permission_tier})</option>
      <option value="plan">Plan</option><option value="project">Project</option><option value="full">Full</option>
    </select></label>
    <p title="Conversation selection takes priority, then this agent default, then Admin. Plan is read-only with no commands. Project limits file tools to the workspace; commands still run with your privileges. Full has no fences. These modes are not OS isolation.">Used unless a conversation picks its own access. Modes are not OS isolation; commands run with your privileges.</p>
    <button type="button" disabled={disabled || busy || tier === saved} onClick={() => void save()}>Save access default</button>
    {status && <p role="status">{status}</p>}{error && <p role="alert">{error}</p>}
  </section>;
}
