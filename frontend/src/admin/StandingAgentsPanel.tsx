import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView, StandingAgentDefinition } from '../bridge/requestPolicyWire';
import type { PalaceMemory } from '../bridge/palaceWire';
import type { ProviderTopologyObservation } from './providerTopologyObservation';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { HeartbeatPanel } from './HeartbeatPanel';
import { PalaceInstructionPicker } from './PalaceInstructionPicker';
import { readAgentDef, validContextWindow, writeAgentDef, type AgentDefForm } from './agentDefBody';
import { AgentDefRejected, findAgentDef, mutationFor } from './agentDefPalace';
import { AgentDefUnconfirmed, confirmElection, confirmPalaceSave, electionFor, readConfigAfterPalaceSave, type AgentDefPending } from './agentDefOperation';
import { AgentDefinitionSubmit } from './AgentDefinitionSubmit';
import './standingAgents.css';

const emptyForm = (): AgentDefForm => ({ name: '', enabled: true, standing: true, instructions: '', model: '', contextWindow: '', persona: null, role: null });
const historicalForm = (agent: StandingAgentDefinition): AgentDefForm => ({ name: agent.display_name, enabled: agent.enabled,
  standing: agent.standing ?? true, instructions: agent.instructions, model: agent.model ?? '', contextWindow: agent.contextWindow === undefined ? '' : String(agent.contextWindow),
  persona: agent.persona ?? null, role: agent.role ?? null });
const message = (reason: unknown): string => {
  if (reason instanceof Error) return reason.message;
  if (reason && typeof reason === 'object' && 'message' in reason && typeof reason.message === 'string') {
    const code = 'code' in reason && typeof reason.code === 'string' ? `${reason.code}: ` : '';
    return code + reason.message;
  }
  return 'Standing-agent authority is unavailable.';
};
const PRIME_ID = 'agent:prime:main';

export interface StandingAgentsPanelProps {
  readonly client: HostClient;
  readonly topology: ProviderTopologyObservation;
  readonly onNewAgentConversation?: (definition: StandingAgentDefinition) => Promise<void> | void;
}

export function StandingAgentsPanel({ client, topology, onNewAgentConversation }: StandingAgentsPanelProps) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [selectedId, setSelectedId] = useState('');
  const [source, setSource] = useState<PalaceMemory | null>(null);
  const [historical, setHistorical] = useState(false);
  const [draft, setDraft] = useState<AgentDefForm>(emptyForm);
  const [saved, setSaved] = useState<AgentDefForm>(emptyForm);
  const [idDraft, setIdDraft] = useState(''); const [savedId, setSavedId] = useState('');
  const [pending, setPending] = useState<Record<string, AgentDefPending>>({});
  const [loading, setLoading] = useState(false);
  const [savingId, setSavingId] = useState<string | null>(null);
  const selectionEpoch = useRef(0);
  const contextWindowInput = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const [contextWindowError, setContextWindowError] = useState<string | null>(null);
  const selected = useMemo(() => config?.standing_agents.find((agent) => agent.standing_agent_id === selectedId), [config, selectedId]);
  const dirty = idDraft !== savedId || JSON.stringify(draft) !== JSON.stringify(saved);
  const activePending = pending[idDraft];
  const busy = loading || savingId === idDraft;
  const rememberPending = (operation: AgentDefPending | null, agentId: string) => setPending((current) => {
    const next = { ...current };
    if (operation) next[agentId] = operation; else delete next[agentId];
    return next;
  });

  const choose = useCallback(async (agent: StandingAgentDefinition | undefined) => {
    selectionEpoch.current += 1;
    setContextWindowError(null);
    setSelectedId(agent?.standing_agent_id ?? ''); setError(null);
    setIdDraft(agent?.standing_agent_id ?? ''); setSavedId(agent?.standing_agent_id ?? '');
    if (!agent) { setHistorical(false); setSource(null); setDraft(emptyForm()); setSaved(emptyForm()); return; }
    if (!agent.source) {
      const form = historicalForm(agent); setHistorical(true); setSource(null); setDraft(form); setSaved(form);
      setStatus('Historical definition is read-only. Create a Palace version to make a new election.'); return;
    }
    setLoading(true);
    try {
      const ref = agent.source.reference;
      const memory = await client.palaceMemoryGet({ database: ref.database, memory_id: ref.memory_id });
      if (memory.subject !== agent.standing_agent_id || memory.memory_type !== 'agent_def' || memory.archived)
        throw new Error('Elected Palace source is missing or has the wrong identity. No edit was opened.');
      const form = readAgentDef(memory.content);
      setHistorical(false); setSource(memory); setDraft(form); setSaved(form);
      setStatus(`Palace source #${memory.id} loaded at ${memory.updated_at}.`);
    } catch (reason) { setHistorical(true); setSource(null); setError(`Cannot edit Palace definition: ${message(reason)}`); }
    finally { setLoading(false); }
  }, [client]);
  const load = useCallback(async (preferredId?: string) => {
    setLoading(true); setError(null); setContextWindowError(null);
    try {
      const next = await client.readConfig(); setConfig(next);
      const id = preferredId ?? selectedId;
      const agent = next.standing_agents.find((item) => item.standing_agent_id === id)
        ?? next.standing_agents.find((item) => item.standing_agent_id === PRIME_ID) ?? next.standing_agents[0];
      await choose(agent); setStatus(`Configuration revision ${next.revision} loaded.`);
    } catch (reason) { setError(message(reason)); }
    finally { setLoading(false); }
  }, [client, choose, selectedId]);
  useEffect(() => { void load(); }, [client]);
  const update = (patch: Partial<AgentDefForm>) => { setDraft((current) => ({ ...current, ...patch })); setError(null); setStatus(null); setContextWindowError(null); };
  const newAgent = () => { selectionEpoch.current += 1; setSelectedId(''); setSource(null); setHistorical(false); setIdDraft(''); setSavedId('');
    setDraft(emptyForm()); setSaved(emptyForm()); setError(null); setContextWindowError(null); setStatus('New Palace agent definition.'); };
  const createPalaceVersion = () => { setHistorical(false); setSource(null); setSaved(emptyForm());
    setContextWindowError(null);
    setStatus('A new Palace source will be created for this historical agent. Its old election stays intact until this save succeeds.'); };
  const loadExisting = async () => {
    if (!idDraft.trim()) { setError('Enter an agent ID first.'); return; }
    setLoading(true); setError(null); setContextWindowError(null);
    try {
      const found = await findAgentDef(client, idDraft.trim());
      if (!found) throw new Error('No active Palace agent_def has this exact Subject.');
      const form = readAgentDef(found.content); setSource(found); setHistorical(false); setDraft(form); setSaved(form); setSavedId(idDraft.trim());
      setStatus(`Palace source #${found.id} loaded. Save to elect a changed version, or elect this version as it stands.`);
    } catch (reason) { setError(message(reason)); }
    finally { setLoading(false); }
  };
  const elect = async (state: Extract<AgentDefPending, { phase: 'election' }>, epoch: number) => {
    const result = await confirmElection(client, state, (command) => rememberPending(command, command.agentId));
    rememberPending(null, state.agentId);
    setConfig(result.config);
    if (selectionEpoch.current === epoch) await choose(result.elected);
    setStatus(result.superseded
      ? `Palace definition #${state.memory.id} was elected for ${state.agentId}, then a newer election replaced it.`
      : `Palace definition #${state.memory.id} is elected for ${state.agentId}.`);
    if (result.consumerErrors.length) setError(`Election committed; a consumer reported: ${result.consumerErrors.join('; ')}`);
  };
  const save = async () => {
    if (!config || busy || savingId || historical) return;
    if (!idDraft.trim() || idDraft !== idDraft.trim() || !draft.name.trim()) { setError('Enter an exact stable agent ID and nonempty display name.'); return; }
    const contextWindow = draft.contextWindow.trim();
    if (!validContextWindow(contextWindow)) {
      setContextWindowError('Context window must be a positive whole number, or blank.');
      contextWindowInput.current?.focus(); return;
    }
    setContextWindowError(null);
    const agentId = idDraft; const epoch = selectionEpoch.current;
    setSavingId(agentId); setError(null); setStatus(`Saving ${agentId}…`);
    try {
      if (activePending?.phase === 'election') { await elect(activePending, epoch); return; }
      let palace = activePending?.phase === 'palace' ? activePending : null;
      if (!palace) {
        const found = await findAgentDef(client, agentId);
        if (!source && found) throw new Error('An active Palace agent_def already has this Subject. Load it before editing or electing.');
        if (source && found?.id !== source.id) throw new AgentDefRejected('The Palace source for this agent was replaced. Your draft was kept.');
        if (source && !dirty) {
          const current = await client.readConfig();
          const next = electionFor(source, selected?.revision ?? 0, current.revision);
          rememberPending(next, agentId); await elect(next, epoch); return;
        }
        const body = writeAgentDef(source?.content ?? '', draft);
        if (new TextEncoder().encode(body).length > 65536) throw new Error('Agent definition exceeds 65,536 UTF-8 bytes.');
        palace = { phase: 'palace', agentId, definitionRevision: selected?.revision ?? 0,
          mutation: mutationFor(agentId, body, source) };
        rememberPending(palace, agentId);
      }
      const memory = await confirmPalaceSave(client, palace);
      const current = await readConfigAfterPalaceSave(client, palace);
      if (selectionEpoch.current === epoch) {
        setSource(memory); setSaved(draft); setSavedId(agentId);
      }
      const currentAgent = current.standing_agents.find((item) => item.standing_agent_id === agentId);
      if ((currentAgent?.revision ?? 0) !== palace.definitionRevision) {
        rememberPending(null, agentId); setConfig(current);
        throw new AgentDefRejected(`Palace saved definition #${memory.id}, but ${agentId} was elected again by another edit. Your saved source was not elected over it.`);
      }
      const next = electionFor(memory, palace.definitionRevision, current.revision);
      rememberPending(next, agentId); await elect(next, epoch);
    } catch (reason) {
      if (reason instanceof AgentDefRejected || !(reason instanceof AgentDefUnconfirmed)) rememberPending(null, agentId);
      setError(`${message(reason)}${reason instanceof AgentDefUnconfirmed ? ' The app retained this operation for reconciliation.' : ''}`);
      setStatus(null);
    }
    finally { setSavingId(null); }
  };
  // A pending Palace edit or unsaved draft does not prevent opening the
  // currently elected agent. Conversation admission resolves that definition
  // again at the host, so this button needs only the selected stable ID.
  const canStart = !busy && selected?.enabled && onNewAgentConversation;
  const startConversation = async () => {
    if (!canStart || !selected) return;
    setLoading(true); setError(null);
    try { await onNewAgentConversation(selected); setStatus(`New conversation requested for ${selected.display_name}.`); }
    catch (reason) { setError(message(reason)); } finally { setLoading(false); }
  };
  return <section className="standingAgents" aria-label="Standing agents administration">
    <header className="standingAgents__header"><div><h2>Standing agents</h2><p>Save agent definitions in Palace, then elect the exact saved version for new turns.</p></div>
      <div className="standingAgents__revision">{config ? `Configuration revision ${config.revision}` : 'Configuration unavailable'}</div></header>
    {error && <div className="standingAgents__error" role="alert">{error}</div>}{status && <div className="standingAgents__status" role="status">{status}</div>}
    {!config ? <p className="standingAgents__muted">{busy ? 'Reading standing agents…' : 'No configuration readback.'}</p> : <div className="standingAgents__body">
      <div className="standingAgents__list" aria-label="Elected standing agents">
        {config.standing_agents.map((agent) => <button type="button" key={agent.standing_agent_id} disabled={loading}
          className={agent.standing_agent_id === selectedId ? 'standingAgents__row standingAgents__row--selected' : 'standingAgents__row'}
          aria-pressed={agent.standing_agent_id === selectedId} onClick={() => void choose(agent)}>
          <StatusIndicator state={agent.enabled ? stateFor('healthy') : stateFor('unknown')} showWord={false} />
          <span className="standingAgents__state">{agent.enabled ? 'Enabled' : 'Disabled'}</span>
          <span><strong>{agent.display_name}</strong><small>{agent.standing_agent_id} · revision {agent.revision} · {agent.source ? 'Palace source' : 'historical'}</small></span>
        </button>)}
        {(config.standing_agent_refusals ?? []).map((refusal) => <div className="standingAgents__refusal" key={refusal.standing_agent_id}>
          <StatusIndicator state={stateFor('unavailable')} showWord={false} />
          <span><strong>{refusal.standing_agent_id}</strong><small>Definition revision {refusal.revision} could not be read · {refusal.code} · {refusal.cause}</small></span>
        </div>)}
        <button type="button" className="standingAgents__new" onClick={newAgent} disabled={loading}>New Palace agent</button>
      </div>
      <div className="standingAgents__detail"><form className="standingAgents__form" onSubmit={(event) => { event.preventDefault(); void save(); }}>
        <label><span>Stable agent ID / Palace Subject</span><input value={idDraft} onChange={(event) => setIdDraft(event.target.value)} disabled={busy || !!activePending || !!selected || !!source} maxLength={128} /></label>
        {historical && <><p className="standingAgents__note">This historical definition has no Palace source. It remains read-only until you explicitly create a Palace version.</p>
          <button type="button" onClick={createPalaceVersion} disabled={busy}>Create Palace version</button></>}
        {!historical && <>
          <label><span>Display name</span><input value={draft.name} onChange={(event) => update({ name: event.target.value })} disabled={busy || !!activePending} maxLength={128} /></label>
          <label className="standingAgents__check"><input type="checkbox" checked={draft.enabled} onChange={(event) => update({ enabled: event.target.checked })} disabled={busy || !!activePending} /><span>Enabled for new turns</span></label>
          <label className="standingAgents__check"><input type="checkbox" checked={draft.standing} onChange={(event) => update({ standing: event.target.checked })} disabled={busy || !!activePending} /><span>Start as standing agent</span></label>
          <label><span>Instructions</span><textarea value={draft.instructions} onChange={(event) => update({ instructions: event.target.value })} disabled={busy || !!activePending} rows={6} /></label>
          <label><span>Preferred model (optional)</span><input value={draft.model} onChange={(event) => update({ model: event.target.value })} disabled={busy || !!activePending} maxLength={1024} autoComplete="off" /></label>
          <label><span>Context window (tokens; optional)</span><input ref={contextWindowInput} value={draft.contextWindow} onChange={(event) => update({ contextWindow: event.target.value })} disabled={busy || !!activePending} maxLength={16} inputMode="numeric" autoComplete="off" aria-invalid={contextWindowError ? true : undefined} aria-describedby="standing-agent-context-window-help" />
            <small id="standing-agent-context-window-help" role={contextWindowError ? 'alert' : undefined}>{contextWindowError ?? 'Blank uses the provider window. A value sets this agent’s preparation budget and cannot increase the provider limit. On local Ollama it is also sent as num_ctx, so Ollama loads the model with this window: a larger window uses more memory, and above the model’s own maximum it is capped there.'}</small></label>
          <PalaceInstructionPicker key={`${selectedId}:persona`} client={client} label="Soul" value={draft.persona} onChange={(persona) => update({ persona })} disabled={busy || !!activePending} applied={!!selected?.persona && selected.persona.digest === draft.persona?.digest} />
          <PalaceInstructionPicker key={`${selectedId}:role`} client={client} label="Role" value={draft.role} onChange={(role) => update({ role })} disabled={busy || !!activePending} applied={!!selected?.role && selected.role.digest === draft.role?.digest} />
          {source && <details className="standingAgents__legacy"><summary>Exact Palace source and retained optional fields</summary><code>{source.content}</code><p>Source #{source.id} · updated {source.updated_at}. Fallbacks, thinking, effort, token, context, and temperature fields remain in these source bytes when you save.</p></details>}
        </>}
        <div className="standingAgents__actions">
          <AgentDefinitionSubmit historical={historical} busy={busy} saving={!!savingId} sourceLoaded={source !== null} dirty={dirty} pending={!!activePending} />
          {!historical && !source && <button type="button" onClick={() => void loadExisting()} disabled={busy || !!activePending}>Load Palace definition for ID</button>}
          <button type="button" onClick={() => void load(selectedId)} disabled={loading}>Reload agents</button>
          <button type="button" onClick={() => void startConversation()} disabled={!canStart}>New conversation</button>
        </div>
        {activePending && <p className="standingAgents__note">The {activePending.phase === 'palace' ? 'Palace save' : 'election'} for {idDraft} remains unconfirmed after automatic checks. Gormlin kept the operation identity for a later check; other agents remain available.</p>}
        {selected && <p className="standingAgents__note">Elected revision {selected.revision} · digest {selected.digest}{selected.source ? ` · Palace memory #${selected.source.reference.memory_id}` : ''}</p>}
      </form>{selected && <HeartbeatPanel key={selected.standing_agent_id} client={client} agentID={selected.standing_agent_id} topology={topology} />}</div>
    </div>}
  </section>;
}
export default StandingAgentsPanel;
