import type { AgentRuntimeDraft } from './agentRuntime';

export interface StandingAgentRuntimeProps {
  readonly draft: AgentRuntimeDraft;
  readonly disabled: boolean;
  readonly onChange: (next: AgentRuntimeDraft) => void;
}

const EFFORTS = ['minimal', 'low', 'medium', 'high', 'max'];

/** Per-agent overrides of the General defaults. Empty means inherit; saved with the agent's Save button. */
export function StandingAgentRuntime({ draft, disabled, onChange }: StandingAgentRuntimeProps) {
  const set = (patch: Partial<AgentRuntimeDraft>) => onChange({ ...draft, ...patch });
  const active = Object.values(draft).some((value) => value.trim() !== '');
  return <details className="standingAgents__runtime" open={active || undefined}>
    <summary>Runtime overrides{active ? ' (set)' : ''}</summary>
    <p className="standingAgents__note">Leave a field empty to use the General defaults. These are read by the agent's next turn.</p>
    <label><span>Model</span><input value={draft.model} onChange={(event) => set({ model: event.target.value })} disabled={disabled} autoComplete="off" placeholder="Provider model id" /></label>
    <label><span>Fallback models (one per line, tried in order)</span><textarea value={draft.fallbacks} onChange={(event) => set({ fallbacks: event.target.value })} disabled={disabled} rows={3} /></label>
    <label><span>Effort</span><input value={draft.effort} list="standing-agent-efforts" onChange={(event) => set({ effort: event.target.value })} disabled={disabled} autoComplete="off" placeholder="Inherit" /></label>
    <datalist id="standing-agent-efforts">{EFFORTS.map((effort) => <option key={effort} value={effort} />)}</datalist>
    <label><span>Max tokens</span><input value={draft.maxTokens} onChange={(event) => set({ maxTokens: event.target.value })} disabled={disabled} inputMode="numeric" autoComplete="off" placeholder="Inherit" /></label>
    <label><span>Context window</span><input value={draft.contextWindow} onChange={(event) => set({ contextWindow: event.target.value })} disabled={disabled} inputMode="numeric" autoComplete="off" placeholder="Inherit" /></label>
    <label><span>Temperature (0 to 2)</span><input value={draft.temperature} onChange={(event) => set({ temperature: event.target.value })} disabled={disabled} inputMode="decimal" autoComplete="off" placeholder="Inherit" /></label>
    <label><span>Personal Palace database</span><input value={draft.database} onChange={(event) => set({ database: event.target.value })} disabled={disabled} autoComplete="off" placeholder="Default database" /></label>
  </details>;
}
