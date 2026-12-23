import { useEffect } from 'react';
import type { StandingAgentDefinition } from '../bridge/configClient';
import { revealInNearestScrollOwner } from '../primitives/revealInScrollOwner';

interface AgentFocusOptions {
  readonly focusAgent?: string;
  readonly onAgentFocused?: () => void;
  readonly agents?: readonly StandingAgentDefinition[];
  readonly busy: boolean;
  readonly touched: boolean;
  readonly selectedId: string;
  readonly choose: (agent: StandingAgentDefinition) => Promise<boolean>;
  readonly setStatus: (status: string) => void;
}

// Scrolls the panel that holds the heartbeats and nothing around it: scrollIntoView also moves the clipped page,
// which hides the tab bar with no way to scroll back.
const showHeartbeats = () => requestAnimationFrame(() => {
  const target = document.getElementById('agent-heartbeats');
  if (!target) return;
  target.focus({ preventScroll: true });
  revealInNearestScrollOwner(target, true);
});

/**
 * Shows one agent's heartbeats when another surface asks for it, such as an alert about a scheduled run. It waits for
 * the roster, and never replaces edits that are not saved: it then says which agent to open.
 */
export function useAgentFocus({ focusAgent, onAgentFocused, agents, busy, touched, selectedId, choose, setStatus }: AgentFocusOptions) {
  useEffect(() => {
    if (!focusAgent || !agents || busy) return;
    onAgentFocused?.();
    if (focusAgent === selectedId) { showHeartbeats(); return; }
    const agent = agents.find((item) => item.standing_agent_id === focusAgent);
    if (!agent) { setStatus('The agent of that schedule is no longer in the list.'); return; }
    if (touched) { setStatus(`Save or reload this agent first, then choose ${agent.display_name} to see its heartbeats.`); return; }
    void choose(agent).then((chosen) => { if (chosen) showHeartbeats(); });
  }, [focusAgent, agents, busy, touched, selectedId, choose, onAgentFocused, setStatus]);
}
