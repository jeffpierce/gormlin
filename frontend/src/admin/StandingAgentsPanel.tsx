import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView, StandingAgentDefinition } from '../bridge/configClient';
import type { PalaceMemory } from '../bridge/generated/palace.gen';
import type { ProviderTopologyObservation } from './providerTopologyObservation';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { HeartbeatPanel } from './HeartbeatPanel';
import { AGENT_LAYERS, AGENTS_DATABASE, PRIME_ID, commandId, writeAgentDefFields, type AgentLayer } from './agentEntries';
import { BLANK_RUNTIME, readAgentRuntime, runtimeProblem, type AgentRuntimeDraft, type RuntimeProblem } from './agentRuntime';
import type { RetiredAgent } from '../bridge/agentLifecycleClient';
import { listAgentEntries } from './agentEntryList';
import { StandingAgentRuntime } from './StandingAgentRuntime';
import { UnreadableAgentRow } from './UnreadableAgentRow';
import type { PalaceMemorySummary } from '../bridge/generated/palace.gen';
import './standingAgents.css';

interface EntryDraft { readonly memory: PalaceMemory | null; readonly number: string; readonly text: string }
type Entries = Record<AgentLayer, EntryDraft>;
const blankEntries = (): Entries => ({ soul: { memory: null, number: '', text: '' }, role: { memory: null, number: '', text: '' }, agent_instructions: { memory: null, number: '', text: '' } });
const message = (reason: unknown): string => reason instanceof Error ? reason.message
  : reason && typeof reason === 'object' && 'message' in reason && typeof reason.message === 'string' ? reason.message : 'The Palace agents database is unavailable.';
const entryOf = (agent: StandingAgentDefinition | undefined, layer: AgentLayer): number | undefined =>
  layer === 'soul' ? agent?.soul_entry : layer === 'role' ? agent?.role_entry : agent?.agent_instructions_entry;

export interface StandingAgentsPanelProps {
  readonly client: HostClient;
  readonly topology: ProviderTopologyObservation;
  readonly onNewAgentConversation?: (definition: StandingAgentDefinition) => Promise<void> | void;
  /** Reports whether the form holds edits not yet saved, so the Admin rail can badge it. */
  readonly onUnsavedChange?: (unsaved: boolean) => void;
}

export function StandingAgentsPanel({ client, topology, onNewAgentConversation, onUnsavedChange }: StandingAgentsPanelProps) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [selectedId, setSelectedId] = useState('');
  const [isNew, setIsNew] = useState(false);
  const [idDraft, setIdDraft] = useState('');
  const [agentDef, setAgentDef] = useState<PalaceMemory | null>(null);
  const [name, setName] = useState(''); const [enabled, setEnabled] = useState(true); const [standing, setStanding] = useState(true);
  const [entries, setEntries] = useState<Entries>(blankEntries);
  const [runtime, setRuntime] = useState<AgentRuntimeDraft>(BLANK_RUNTIME);
  // A refused runtime value is shown at its own field, not in the section-wide error; it lasts
  // until the runtime draft is edited or replaced by another agent, a new agent or a reload.
  const [fieldProblem, setFieldProblem] = useState<RuntimeProblem | null>(null);
  const [choices, setChoices] = useState<Record<AgentLayer, readonly PalaceMemorySummary[]>>({ soul: [], role: [], agent_instructions: [] });
  const [retired, setRetired] = useState<readonly RetiredAgent[]>([]);
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);
  useEffect(() => { onUnsavedChange?.(touched); return () => onUnsavedChange?.(false); }, [touched, onUnsavedChange]);
  const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const selected = useMemo(() => config?.standing_agents.find((agent) => agent.standing_agent_id === selectedId), [config, selectedId]);

  const readEntry = useCallback(async (entry: number | undefined): Promise<EntryDraft> => {
    if (!entry) return { memory: null, number: '', text: '' };
    const memory = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: entry });
    return { memory, number: String(entry), text: memory.content };
  }, [client]);
  const choose = useCallback(async (agent: StandingAgentDefinition | undefined) => {
    setIsNew(false); setSelectedId(agent?.standing_agent_id ?? ''); setError(null); setFieldProblem(null); setTouched(false);
    if (!agent) { setAgentDef(null); setEntries(blankEntries()); setRuntime(BLANK_RUNTIME); return; }
    setName(agent.display_name); setEnabled(agent.enabled); setStanding(agent.standing ?? false);
    setBusy(true);
    try {
      const def = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: agent.agent_def_entry });
      const [soul, role, agentInstructions] = await Promise.all(AGENT_LAYERS.map((layer) => readEntry(entryOf(agent, layer.key))));
      setAgentDef(def); setRuntime(readAgentRuntime(def.content)); setEntries({ soul: soul!, role: role!, agent_instructions: agentInstructions! });
      setStatus(`Editing ${agent.display_name}.`);
    } catch (reason) { setError(`Could not read this agent's entries: ${message(reason)}`); }
    finally { setBusy(false); }
  }, [client, readEntry]);
  const load = useCallback(async (preferredId?: string) => {
    setBusy(true); setError(null);
    try {
      const next = await client.readConfig(); setConfig(next);
      setChoices(await listAgentEntries(client));
      setRetired(await client.agentRetired());
      const id = preferredId ?? selectedId;
      await choose(next.standing_agents.find((a) => a.standing_agent_id === id)
        ?? next.standing_agents.find((a) => a.standing_agent_id === PRIME_ID) ?? next.standing_agents[0]);
    } catch (reason) { setError(message(reason)); }
    finally { setBusy(false); }
  }, [client, choose, selectedId]);
  useEffect(() => { void load(); }, [client]);

  const editRuntime = (next: AgentRuntimeDraft) => {
    setRuntime(next); setTouched(true); setStatus(null);
    if (fieldProblem) { console.info('admin.agents.runtime.problem_cleared', { field: fieldProblem.field, cause: 'edited' }); setFieldProblem(null); }
  };
  const setEntry = (layer: AgentLayer, patch: Partial<EntryDraft>) => { setTouched(true); setEntries((current) => ({ ...current, [layer]: { ...current[layer], ...patch } })); setStatus(null); };
  const pointAt = async (layer: AgentLayer, raw: string) => {
    setEntry(layer, { number: raw });
    const entry = Number(raw);
    if (!raw.trim() || !Number.isSafeInteger(entry) || entry < 1) { setEntry(layer, { number: raw, memory: null, text: '' }); return; }
    try { setEntry(layer, await readEntry(entry)); } catch (reason) { setError(`Could not read that saved text: ${message(reason)}`); }
  };
  const newAgent = () => { setIsNew(true); setSelectedId(''); setIdDraft(''); setAgentDef(null); setName(''); setEnabled(true); setStanding(false); setEntries(blankEntries()); setRuntime(BLANK_RUNTIME); setFieldProblem(null); setTouched(false); setError(null); setStatus('New agent: give it an id, a name and its soul, role and instructions.'); };

  const save = async () => {
    const agentId = isNew ? idDraft.trim() : selectedId;
    if (!agentId || /\s/.test(agentId) || !name.trim()) { setError('An agent needs an id without spaces and a name.'); return; }
    // A second agent_def for an id makes that agent unavailable (the host refuses it); checking
    // here also keeps this save from writing soul, role and instructions entries first.
    if (isNew && (config?.standing_agents.some((agent) => agent.standing_agent_id === agentId)
      || (config?.standing_agent_refusals ?? []).some((refusal) => refusal.standing_agent_id === agentId))) {
      setError(`${agentId} is already an agent. Choose it in the list to edit it, or use another id.`); return;
    }
    if (isNew && retired.some((agent) => agent.standing_agent_id === agentId)) {
      setError(`${agentId} is a retired agent. Restore it from the Retired list, or use another id.`); return;
    }
    const problem = runtimeProblem(runtime);
    if (problem) {
      console.info('admin.agents.runtime.refused', { standing_agent_id: agentId, field: problem.field, cause: problem.cause, effect: 'nothing saved; message shown at the field' });
      setError(null); setFieldProblem(problem); return;
    }
    setBusy(true); setError(null); setStatus(`Saving ${name.trim()}…`);
    try {
      const numbers: Record<AgentLayer, number | null> = { soul: null, role: null, agent_instructions: null };
      for (const layer of AGENT_LAYERS) {
        const draft = entries[layer.key];
        if (draft.memory) {
          numbers[layer.key] = draft.memory.id;
          if (draft.text !== draft.memory.content) {
            await client.palaceMemoryMutate({ command_id: commandId(layer.key), database: AGENTS_DATABASE, action: 'save',
              expected_updated_at: draft.memory.updated_at, memory: { ...draft.memory, content: draft.text } });
          }
        } else if (draft.text.trim()) {
          const created = await client.palaceMemoryMutate({ command_id: commandId(layer.key), database: AGENTS_DATABASE, action: 'save', expected_updated_at: '',
            memory: { id: 0, created_at: '', updated_at: '', memory_type: layer.key, subject: `${agentId} ${layer.key}`, content: draft.text, foundational: false, archived: false } });
          numbers[layer.key] = created.memory.id;
        }
      }
      const content = writeAgentDefFields(agentDef?.content ?? '', { name: name.trim(), enabled, standing, entries: numbers, runtime });
      if (!agentDef || content !== agentDef.content) {
        await client.palaceMemoryMutate({ command_id: commandId('agent-def'), database: AGENTS_DATABASE, action: 'save', expected_updated_at: agentDef?.updated_at ?? '',
          memory: agentDef ? { ...agentDef, content } : { id: 0, created_at: '', updated_at: '', memory_type: 'agent_def', subject: agentId, content, foundational: false, archived: false } });
      }
      await load(agentId);
      setStatus(`Saved ${name.trim()}. Its next turn reads these settings.`);
    } catch (reason) { setError(`Not saved: ${message(reason)}`); setStatus(null); }
    finally { setBusy(false); }
  };
  const retire = async () => {
    if (!selected || selected.standing_agent_id === PRIME_ID) return;
    if (!window.confirm(`Retire ${selected.display_name}? It leaves the roster and its soul, role and instructions are archived. You can restore it from the Retired list.`)) return;
    const retiringId = selected.standing_agent_id;
    setBusy(true); setError(null); setStatus(`Retiring ${selected.display_name}…`);
    try {
      const receipt = await client.agentRetire(retiringId);
      await load(PRIME_ID);
      setStatus(`Retired ${receipt.display_name}. Restore it from the Retired list.`);
    } catch (reason) { setError(`Not retired: ${message(reason)}`); setStatus(null); }
    finally { setBusy(false); }
  };
  const restore = async (agentId: string, displayName: string) => {
    setBusy(true); setError(null); setStatus(`Restoring ${displayName}…`);
    try {
      const receipt = await client.agentRestore(agentId);
      await load(agentId);
      setStatus(`Restored ${receipt.display_name}.`);
    } catch (reason) { setError(`Not restored: ${message(reason)}`); setStatus(null); }
    finally { setBusy(false); }
  };
  const deleted = async (agentId: string) => {
    await load(selectedId);
    setStatus(`Deleted the unreadable definition of ${agentId}.`);
  };
  const canStart = !busy && selected?.enabled && onNewAgentConversation;
  const startConversation = async () => {
    if (!canStart || !selected) return;
    setBusy(true); setError(null);
    try { await onNewAgentConversation(selected); setStatus(`New conversation requested for ${selected.display_name}.`); }
    catch (reason) { setError(message(reason)); } finally { setBusy(false); }
  };

  return <section className="standingAgents" aria-label="Standing agents administration">
    <header className="standingAgents__header"><div><h2>Standing agents</h2><p title="Each agent is a soul, a role and agent instructions: three entries in the Palace agents database.">Each agent is soul, role and instructions in Palace.</p></div></header>
    {error && <div className="standingAgents__error" role="alert"><CodedMessage text={error} /></div>}{status && <div className="standingAgents__status" role="status">{status}</div>}
    {!config ? <p className="standingAgents__muted">{busy ? 'Reading standing agents…' : 'No configuration readback.'}</p> : <div className="standingAgents__body">
      <div className="standingAgents__list" aria-label="Standing agents">
        {config.standing_agents.map((agent) => <button type="button" key={agent.standing_agent_id} disabled={busy}
          className={agent.standing_agent_id === selectedId ? 'standingAgents__row standingAgents__row--selected' : 'standingAgents__row'}
          aria-pressed={agent.standing_agent_id === selectedId} onClick={() => void choose(agent)} title={agent.standing_agent_id}>
          <StatusIndicator state={agent.enabled ? stateFor('healthy') : stateFor('unavailable')} showWord={false} />
          <span className="standingAgents__state">{agent.enabled ? 'Enabled' : 'Disabled'}</span>
          <span><strong>{agent.display_name}</strong></span>
        </button>)}
        {(config.standing_agent_refusals ?? []).map((refusal) => <UnreadableAgentRow key={refusal.standing_agent_id} client={client} refusal={refusal} disabled={busy} onDeleted={deleted} />)}
        <button type="button" className="standingAgents__new" onClick={newAgent} disabled={busy}>New agent</button>
        {retired.length > 0 && <div className="standingAgents__retired" aria-label="Retired agents">
          <small>Retired</small>
          {retired.map((agent) => <div className="standingAgents__refusal" key={agent.standing_agent_id} title={agent.standing_agent_id}>
            <span><strong>{agent.display_name}</strong></span>
            <button type="button" disabled={busy} onClick={() => void restore(agent.standing_agent_id, agent.display_name)}>Restore</button>
          </div>)}
        </div>}
      </div>
      <div className="standingAgents__detail"><form className="standingAgents__form" onSubmit={(event) => { event.preventDefault(); void save(); }}>
        {isNew && <label><span>Agent id</span><input value={idDraft} onChange={(event) => { setIdDraft(event.target.value); setTouched(true); }} disabled={busy} maxLength={128} placeholder="agent:name:main" /></label>}
        <label><span>Name</span><input value={name} onChange={(event) => { setName(event.target.value); setTouched(true); }} disabled={busy} maxLength={128} /></label>
        <label className="standingAgents__check"><input type="checkbox" checked={enabled} onChange={(event) => { setEnabled(event.target.checked); setTouched(true); }} disabled={busy} /><span>Enabled for new turns</span></label>
        <label className="standingAgents__check"><input type="checkbox" checked={standing} onChange={(event) => { setStanding(event.target.checked); setTouched(true); }} disabled={busy} /><span>Start on boot (standing)</span></label>
        {AGENT_LAYERS.map((layer) => <fieldset key={layer.key} className="standingAgents__entry">
          <legend>{layer.label} <small>{layer.help}</small></legend>
          <label><span>Saved {layer.label.toLowerCase()}</span><select value={entries[layer.key].number} onChange={(event) => void pointAt(layer.key, event.target.value)} disabled={busy} aria-describedby={`agent-entry-${layer.key}-help`}>
            <option value="">New text</option>
            {entries[layer.key].memory && !choices[layer.key].some((item) => item.id === entries[layer.key].memory!.id) && <option value={entries[layer.key].number}>#{entries[layer.key].memory!.id} {entries[layer.key].memory!.subject}</option>}
            {choices[layer.key].map((item) => <option key={item.id} value={String(item.id)}>#{item.id} {item.subject}</option>)}
          </select></label>
          <small id={`agent-entry-${layer.key}-help`}>{entries[layer.key].memory ? 'Saving changes this saved text for every agent that uses it.' : 'Saving stores this as new text.'}</small>
          <textarea aria-label={layer.label} value={entries[layer.key].text} onChange={(event) => setEntry(layer.key, { text: event.target.value })} disabled={busy} rows={6} />
        </fieldset>)}
        {/* Another agent's definition remounts the overrides, so they start open only when that agent has some. */}
        <StandingAgentRuntime key={agentDef ? `def-${agentDef.id}` : 'new'} draft={runtime} disabled={busy} problem={fieldProblem} onChange={editRuntime} />
        <div className="standingAgents__actions">
          <button type="submit" disabled={busy}>Save</button>
          <button type="button" onClick={() => void load(selectedId)} disabled={busy}>Reload agents</button>
          <button type="button" onClick={() => void startConversation()} disabled={!canStart}>New conversation</button>
          {selected && !isNew && <button type="button" onClick={() => void retire()} disabled={busy || selected.standing_agent_id === PRIME_ID} title={selected.standing_agent_id === PRIME_ID ? 'The primary agent cannot be retired.' : undefined}>Retire agent</button>}
        </div>
      </form>{selected && <HeartbeatPanel key={selected.standing_agent_id} client={client} agentID={selected.standing_agent_id} topology={topology} />}</div>
    </div>}
  </section>;
}
export default StandingAgentsPanel;
