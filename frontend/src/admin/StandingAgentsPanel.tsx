import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { createPushedReadController } from '../bridge/stateTopic';
import type { ConfigView, StandingAgentDefinition } from '../bridge/configClient';
import type { PalaceMemory } from '../bridge/generated/palace.gen';
import type { ProviderTopologyObservation } from './providerTopologyObservation';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { HeartbeatPanel } from './HeartbeatPanel';
import { useAgentFocus } from './useAgentFocus';
import { AGENT_LAYERS, AGENTS_DATABASE, PRIME_ID, commandId, writeAgentDefFields, type AgentLayer } from './agentEntries';
import { BLANK_RUNTIME, readAgentRuntime, runtimeProblem, type AgentRuntimeDraft, type RuntimeProblem } from './agentRuntime';
import type { RetiredAgent } from '../bridge/agentLifecycleClient';
import { listAgentEntries } from './agentEntryList';
import { StandingAgentRuntime } from './StandingAgentRuntime';
import { UnreadableAgentRow } from './UnreadableAgentRow';
import type { PalaceMemorySummary } from '../bridge/generated/palace.gen';
import { StandingAgentFullAuthority, hasFullAuthority, saveFullAuthority } from './StandingAgentFullAuthority';
import { StandingAgentPermission } from './StandingAgentPermission';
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
  /** An agent to select and show the heartbeats of, asked for from another surface. */
  readonly focusAgent?: string;
  readonly onAgentFocused?: () => void;
}

export function StandingAgentsPanel({ client, topology, onNewAgentConversation, onUnsavedChange, focusAgent, onAgentFocused }: StandingAgentsPanelProps) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [selectedId, setSelectedId] = useState('');
  const [isNew, setIsNew] = useState(false);
  const [idDraft, setIdDraft] = useState('');
  const [agentDef, setAgentDef] = useState<PalaceMemory | null>(null);
  const [name, setName] = useState(''); const [enabled, setEnabled] = useState(true); const [standing, setStanding] = useState(true);
  const [entries, setEntries] = useState<Entries>(blankEntries);
  const [authorityDraft, setAuthorityDraft] = useState<boolean>();
  const [runtime, setRuntime] = useState<AgentRuntimeDraft>(BLANK_RUNTIME);
  // A refused runtime value is shown at its own field, not in the section-wide error; it lasts
  // until the runtime draft is edited or replaced by another agent, a new agent or a reload.
  const [fieldProblem, setFieldProblem] = useState<RuntimeProblem | null>(null);
  const [choices, setChoices] = useState<Record<AgentLayer, readonly PalaceMemorySummary[]>>({ soul: [], role: [], agent_instructions: [] });
  const [retired, setRetired] = useState<readonly RetiredAgent[]>([]);
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);
  const selectionGeneration = useRef(0);
  const layerGeneration = useRef<Record<AgentLayer, number>>({ soul: 0, role: 0, agent_instructions: 0 });
  const [pendingLayers, setPendingLayers] = useState<readonly AgentLayer[]>([]);
  const [unresolvedLayers, setUnresolvedLayers] = useState<readonly AgentLayer[]>([]);
  useEffect(() => { onUnsavedChange?.(touched); return () => onUnsavedChange?.(false); }, [touched, onUnsavedChange]);
  const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const selected = useMemo(() => config?.standing_agents.find((agent) => agent.standing_agent_id === selectedId), [config, selectedId]);

  const readEntry = useCallback(async (entry: number | undefined): Promise<EntryDraft> => {
    if (!entry) return { memory: null, number: '', text: '' };
    const memory = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: entry });
    return { memory, number: String(entry), text: memory.content };
  }, [client]);
  const choose = useCallback(async (agent: StandingAgentDefinition | undefined): Promise<boolean> => {
    const generation = ++selectionGeneration.current;
    setError(null); setStatus(null); setPendingLayers([]);
    if (!agent) { setBusy(false); setPendingLayers([]); setUnresolvedLayers([]); setIsNew(false); setSelectedId(''); setIdDraft(''); setAgentDef(null); setName(''); setEnabled(true); setStanding(false); setEntries(blankEntries()); setRuntime(BLANK_RUNTIME); setFieldProblem(null); setTouched(false); setAuthorityDraft(undefined); return true; }
    setBusy(true);
    try {
      const def = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: agent.agent_def_entry });
      const [soul, role, agentInstructions] = await Promise.all(AGENT_LAYERS.map((layer) => readEntry(entryOf(agent, layer.key))));
      if (generation !== selectionGeneration.current) return false;
      setIsNew(false); setSelectedId(agent.standing_agent_id); setName(agent.display_name); setEnabled(agent.enabled); setStanding(agent.standing ?? false);
      setAgentDef(def); setRuntime(readAgentRuntime(def.content)); setEntries({ soul: soul!, role: role!, agent_instructions: agentInstructions! });
      setPendingLayers([]); setUnresolvedLayers([]); setFieldProblem(null); setTouched(false); setAuthorityDraft(undefined);
      setStatus(`Editing ${agent.display_name}.`); return true;
    } catch (reason) { if (generation === selectionGeneration.current) setError(`Could not read ${agent.display_name}; the previous loaded agent and its draft remain selected. ${message(reason)}`); return false; }
    finally { if (generation === selectionGeneration.current) setBusy(false); }
  }, [client, readEntry]);
  const load = useCallback(async (preferredId?: string): Promise<ConfigView | false> => {
    const generation = ++selectionGeneration.current;
    setBusy(true); setPendingLayers([]); setError(null);
    try {
      const next = await client.readConfig();
      const nextChoices = await listAgentEntries(client);
      const nextRetired = await client.agentRetired();
      if (generation !== selectionGeneration.current) return false;
      const id = preferredId ?? selectedId;
      const agent = next.standing_agents.find((a) => a.standing_agent_id === id)
        ?? next.standing_agents.find((a) => a.standing_agent_id === PRIME_ID) ?? next.standing_agents[0];
      const chosen = await choose(agent);
      if (!chosen || selectionGeneration.current !== generation + 1) return false;
      setConfig(next); setChoices(nextChoices); setRetired(nextRetired);
      return next;
    } catch (reason) { if (generation === selectionGeneration.current) setError(message(reason)); return false; }
    finally { if (generation === selectionGeneration.current) setBusy(false); }
  }, [client, choose, selectedId]);
  useEffect(() => { void load(); }, [client]);
  useAgentFocus({ focusAgent, onAgentFocused, agents: config?.standing_agents, busy, touched, selectedId, choose, setStatus });
  // A config revision applied from another surface re-reads the agents. Loading re-selects an agent and replaces the form, so it is
  // skipped (and logged) while the operator has unsaved edits or a save is running; Refresh/Save read it afterwards.
  const guardState = useRef({ touched, busy, load });
  guardState.current = { touched, busy, load };
  useEffect(() => createPushedReadController(client, 'config', async () => {
    const now = guardState.current;
    if (now.touched || now.busy) {
      void client.uiEvent({ level: 'info', event: 'admin.standing_agents.push_read_skipped', surface: 'admin', fields: { cause: now.touched ? 'unsaved_edits' : 'busy' } }).catch(() => undefined);
      return;
    }
    await now.load();
  }, { initialRead: false, minGapMs: 1000 }).dispose, [client]);

  const editRuntime = (next: AgentRuntimeDraft) => {
    setRuntime(next); setTouched(true); setStatus(null);
    if (fieldProblem) { console.info('admin.agents.runtime.problem_cleared', { field: fieldProblem.field, cause: 'edited' }); setFieldProblem(null); }
  };
  const setEntry = (layer: AgentLayer, patch: Partial<EntryDraft>) => { setTouched(true); setEntries((current) => ({ ...current, [layer]: { ...current[layer], ...patch } })); setStatus(null); };
  const pointAt = async (layer: AgentLayer, raw: string) => {
    const generation = selectionGeneration.current;
    const layerToken = ++layerGeneration.current[layer];
    const owner = `${isNew ? idDraft : selectedId}:${agentDef?.id ?? 'new'}`;
    const priorText = entries[layer].text;
    setEntry(layer, { number: raw });
    const entry = Number(raw);
    if (!raw.trim() || !Number.isSafeInteger(entry) || entry < 1) { setPendingLayers((current) => current.filter((item) => item !== layer)); setUnresolvedLayers((current) => current.filter((item) => item !== layer)); setEntry(layer, { number: raw, memory: null, text: '' }); return; }
    setUnresolvedLayers((current) => current.includes(layer) ? current : [...current, layer]);
    setPendingLayers((current) => current.includes(layer) ? current : [...current, layer]);
    try {
      const loaded = await readEntry(entry);
      if (generation !== selectionGeneration.current || layerToken !== layerGeneration.current[layer] || owner !== `${isNew ? idDraft : selectedId}:${agentDef?.id ?? 'new'}`) return;
      setEntries((current) => ({ ...current, [layer]: { ...loaded, text: current[layer].text !== priorText ? current[layer].text : loaded.text } }));
      setUnresolvedLayers((current) => current.filter((item) => item !== layer));
    } catch (reason) { if (generation === selectionGeneration.current && layerToken === layerGeneration.current[layer] && owner === `${isNew ? idDraft : selectedId}:${agentDef?.id ?? 'new'}`) setError(`Could not read that saved text: ${message(reason)}`); }
    finally { if (generation === selectionGeneration.current && layerToken === layerGeneration.current[layer]) setPendingLayers((current) => current.filter((item) => item !== layer)); }
  };
  const newAgent = () => { ++selectionGeneration.current; setPendingLayers([]); setUnresolvedLayers([]); setBusy(false); setIsNew(true); setAuthorityDraft(undefined); setSelectedId(''); setIdDraft(''); setAgentDef(null); setName(''); setEnabled(true); setStanding(false); setEntries(blankEntries()); setRuntime(BLANK_RUNTIME); setFieldProblem(null); setTouched(false); setError(null); setStatus('New agent: give it an id, a name and its soul, role and instructions.'); };

  const save = async () => {
    const agentId = isNew ? idDraft.trim() : selectedId;
    if (busy || pendingLayers.length || unresolvedLayers.length || (!isNew && (!selected || selected.standing_agent_id !== selectedId || agentDef?.subject !== selectedId))) { setError(pendingLayers.length ? 'Wait for the selected saved text to finish loading before saving.' : unresolvedLayers.length ? 'A saved text selection has not loaded successfully. Choose a readable entry or New text before saving.' : 'Load the selected agent successfully before saving.'); return; }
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
              memory: { ...draft.memory, content: draft.text } });
          }
        } else if (draft.text.trim()) {
          const created = await client.palaceMemoryMutate({ command_id: commandId(layer.key), database: AGENTS_DATABASE, action: 'save',
            memory: { id: 0, created_at: '', updated_at: '', memory_type: layer.key, subject: `${agentId} ${layer.key}`, content: draft.text, foundational: false, archived: false } });
          numbers[layer.key] = created.memory.id;
        }
      }
      const content = writeAgentDefFields(agentDef?.content ?? '', { name: name.trim(), enabled, standing, entries: numbers, runtime });
      if (!agentDef || content !== agentDef.content) {
        await client.palaceMemoryMutate({ command_id: commandId('agent-def'), database: AGENTS_DATABASE, action: 'save',
          memory: agentDef ? { ...agentDef, content } : { id: 0, created_at: '', updated_at: '', memory_type: 'agent_def', subject: agentId, content, foundational: false, archived: false } });
      }
      const changedAuthority = agentId !== PRIME_ID && authorityDraft !== undefined &&
        authorityDraft !== hasFullAuthority(config, agentId);
      const consumerErrors = changedAuthority ? await saveFullAuthority(client, agentId, authorityDraft) : [];
      const refreshed = await load(agentId);
      if (consumerErrors.length) {
        setError(`Full authority was saved, but a settings consumer failed. ${consumerErrors.join(', ')}`); setStatus(null); return;
      }
      if (changedAuthority && refreshed && hasFullAuthority(refreshed, agentId) !== authorityDraft) {
        setError('Full authority changed before readback. Review the current setting.'); setStatus(null); return;
      }
      setStatus(refreshed ? `Saved ${name.trim()}.${changedAuthority ? ` Full authority is ${authorityDraft ? 'on' : 'off'} and applies to the next tool decision.` : ' Its next turn reads these settings.'}` : `Save command completed for ${name.trim()}, but the current roster could not be read back. Reload before further edits.`);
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
      const refreshed = await load(PRIME_ID);
      setStatus(refreshed ? `Retired ${receipt.display_name}. Restore it from the Retired list.` : `Retirement completed for ${receipt.display_name}, but roster readback failed. Reload before retrying.`);
    } catch (reason) {
      const uncertain = typeof reason === 'object' && reason !== null && 'code' in reason && (reason as { code: string }).code === 'ERR-COMMIT-CONFLICT';
      if (uncertain) { await load(); setError(`Retirement outcome is uncertain. The current roster was refreshed where possible. ${message(reason)}`); }
      else setError(`Retirement was refused or did not complete: ${message(reason)}`);
      setStatus(null);
    }
    finally { setBusy(false); }
  };
  const restore = async (agentId: string, displayName: string) => {
    setBusy(true); setError(null); setStatus(`Restoring ${displayName}…`);
    try {
      const receipt = await client.agentRestore(agentId);
      const refreshed = await load(agentId);
      setStatus(refreshed ? `Restored ${receipt.display_name}.` : `Restore completed for ${receipt.display_name}, but roster readback failed. Reload before retrying.`);
    } catch (reason) {
      const uncertain = typeof reason === 'object' && reason !== null && 'code' in reason && (reason as { code: string }).code === 'ERR-COMMIT-CONFLICT';
      if (uncertain) { await load(); setError(`Restore outcome is uncertain. The current roster was refreshed where possible. ${message(reason)}`); }
      else setError(`Restore was refused or did not complete: ${message(reason)}`);
      setStatus(null);
    }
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
    <header className="standingAgents__header"><div><h2>Standing agents</h2><p title="Each agent has a soul, a role and agent instructions, saved as three entries.">Each agent has a soul, a role and instructions.</p></div></header>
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
        <label className="standingAgents__check"><input type="checkbox" checked={standing} onChange={(event) => { setStanding(event.target.checked); setTouched(true); }} disabled={busy} /><span>Start when Gormlin starts</span></label>
        <StandingAgentFullAuthority checked={(isNew ? idDraft.trim() : selectedId) === PRIME_ID || (authorityDraft ?? hasFullAuthority(config, selectedId))}
          disabled={busy || selectedId === PRIME_ID || (!selected && !isNew) || (isNew && idDraft.trim() === PRIME_ID)}
          onChange={(value) => { setAuthorityDraft(value); setTouched(true); setStatus(null); }} />
        {AGENT_LAYERS.map((layer) => <fieldset key={layer.key} className="standingAgents__entry">
          <legend>{layer.label} <small>{layer.help}</small></legend>
          <label><span>Saved {layer.label.toLowerCase()}</span><select value={entries[layer.key].number} onChange={(event) => void pointAt(layer.key, event.target.value)} disabled={busy} aria-describedby={`agent-entry-${layer.key}-help`}>
            <option value="">New text</option>
            {entries[layer.key].memory && !choices[layer.key].some((item) => item.id === entries[layer.key].memory!.id) && <option value={entries[layer.key].number}>{layer.label} · current entry</option>}
            {choices[layer.key].map((item) => <option key={item.id} value={String(item.id)}>{layer.label} · {item.subject} · saved {new Date(item.updated_at).toLocaleDateString()}</option>)}
          </select></label>
          <small id={`agent-entry-${layer.key}-help`}>{entries[layer.key].memory ? 'Saving changes this saved text for every agent that uses it.' : 'Saving stores this as new text.'}</small>
          <textarea aria-label={layer.label} value={entries[layer.key].text} onChange={(event) => setEntry(layer.key, { text: event.target.value })} disabled={busy} rows={6} />
        </fieldset>)}
        {/* Another agent's definition remounts the overrides, so they start open only when that agent has some. */}
        <StandingAgentRuntime key={agentDef ? `def-${agentDef.id}` : 'new'} draft={runtime} disabled={busy} problem={fieldProblem} onChange={editRuntime} />
        <div className="standingAgents__actions">
          <button type="submit" disabled={busy || pendingLayers.length > 0 || unresolvedLayers.length > 0}>{pendingLayers.length ? 'Loading selected text.' : unresolvedLayers.length ? 'Resolve text selection to save.' : 'Save'}</button>
          <button type="button" onClick={() => void load(selectedId)} disabled={busy}>Reload agents</button>
          <button type="button" onClick={() => void startConversation()} disabled={!canStart}>New conversation</button>
          {selected && !isNew && <button type="button" onClick={() => void retire()} disabled={busy || selected.standing_agent_id === PRIME_ID} title={selected.standing_agent_id === PRIME_ID ? 'The primary agent cannot be retired.' : undefined}>Retire agent</button>}
        </div>
      </form>{selected && <StandingAgentPermission key={selected.standing_agent_id} client={client} config={config} agentID={selected.standing_agent_id} onRefresh={setConfig} disabled={busy} />}
        {selected && <HeartbeatPanel key={selected.standing_agent_id} client={client} agentID={selected.standing_agent_id} topology={topology} />}</div>
    </div>}
  </section>;
}
export default StandingAgentsPanel;
