import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { PRIME_ID } from './agentEntries';

export function hasFullAuthority(config: ConfigView | null, id: string): boolean {
  return id === PRIME_ID || config?.standing_agent_full_authority?.[id] === true;
}

export async function saveFullAuthority(client: HostClient, id: string, granted: boolean) {
  const receipt = await client.applyConfig({ patch: { standing_agent_full_authority: { standing_agent_id: id, granted } } });
  if (receipt.outcome !== 'applied') throw new Error(receipt.message);
  return receipt.consumer_errors ?? [];
}

export function StandingAgentFullAuthority({ checked, disabled, onChange }: {
  checked: boolean;
  disabled: boolean;
  onChange: (granted: boolean) => void;
}) {
  return <div>
    <label className="standingAgents__check">
      <input type="checkbox" checked={checked} disabled={disabled} aria-describedby="standing-agent-authority-help"
        onChange={(event) => onChange(event.target.checked)} />
      <span>Same authority as Prime</span>
    </label>
    <p id="standing-agent-authority-help" className="standingAgents__note">Lets this agent install MCP servers, change roles and manage agents from its own chats. Its helpers and workers stay limited.</p>
  </div>;
}
