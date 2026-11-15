import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import type { DAGCreateCommand, DAGDefinition, DAGMutation, DAGNativeAbandonRetryReceipt, DAGOrdinaryOrphanRetryReceipt, DAGSnapshot, DAGTaskCommand, DAGTaskSnapshot, DAGTaskSpec } from '../bridge/generated/dag.gen';
import { routeModelChoices, type HeartbeatChoice } from '../bridge/routeModelChoices';
import { subscribeProviderModelInvalidation } from '../bridge/providerModelInvalidationEvents';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { newestRun } from './newestRun';
import './dag.css';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { ReviewEvidence } from './ReviewEvidence';
import { reasonText } from '../control-plane/reasonText';
import { adminErrorText } from '../admin/adminErrorText';
import { useDisclosureOpen } from './useDisclosureOpen';
import { classifyDAGMutationFailure } from './dagMutationFailure';
import { readRetainedDAGMutation as readRetainedForPage, setRetainedDAGMutation as setRetainedForPage, subscribeRetainedDAGMutation as subscribeRetainedForPage, type RetainedDAGMutation as Retained } from './dagMutationRetention';

type FocusRef = { current: HTMLElement | null };
type DraftTask = { key: string; title: string; instructions: string; standing_agent_id: string; route_model: HeartbeatChoice | null; depends_on: string[]; reviews: string };
type Draft = { title: string; parent_route_model: HeartbeatChoice | null; tasks: DraftTask[] };
type ChoiceOption = { key: string; label: string; choice: HeartbeatChoice; unavailable?: string; manual?: boolean };
type Busy = 'create' | 'control' | null;

const emptyTask = (): DraftTask => ({ key: '', title: '', instructions: '', standing_agent_id: '', route_model: null, depends_on: [], reviews: '' });
const emptyDraft = (): Draft => ({ title: '', parent_route_model: null, tasks: [] });
const choiceKey = (choice: HeartbeatChoice) => JSON.stringify([choice.account_id, choice.route_instance_id, choice.vendor_model_id, choice.execution_mode, choice.observation_id]);
const errorText = (error: unknown): string => adminErrorText(error, 'The Jobs system host reply was unavailable.');
const retainedScope = (retained: Retained): string => retained.kind === 'create'
  ? `conversation ${retained.payload.conversation_id} · head ${retained.payload.expected_head_id} · attachment ${retained.payload.attachment_id}@${retained.payload.attachment_revision}`
  : `run ${retained.payload.run_id} · task ${retained.payload.task_id} · attempt ${retained.payload.expected_attempt_id}`;
const indicatorFor = (value: string) => {
  if (value === 'running') return stateFor('running');
  if (value === 'completed') return stateFor('completed');
  if (value === 'failed') return stateFor('failed');
  if (value === 'cancelled') return stateFor('cancelled');
  if (value === 'held') return stateFor('holding');
  if (value === 'interrupted') return stateFor('interrupted');
  return stateFor('pending');
};
const localAbandonResult = (attempt: DAGTaskSnapshot['attempts'][number] | undefined) => attempt?.state === 'interrupted' && attempt.operation_id !== undefined
  ? attempt.results.find((result) => (result.source.kind === 'native_local_abandon' || result.source.kind === 'ordinary_local_abandon') && result.outcome === 'interrupted' && result.source.operation_id === attempt.operation_id)
  : undefined;
const bytes = (value: string): number => typeof TextEncoder === 'undefined' ? value.length : new TextEncoder().encode(value).length;
const hasCycle = (tasks: readonly DraftTask[]): boolean => {
  const edges = new Map(tasks.map((task) => [task.key, task.depends_on])); const visiting = new Set<string>(); const done = new Set<string>();
  const visit = (key: string): boolean => { if (visiting.has(key)) return true; if (done.has(key)) return false; visiting.add(key); for (const dep of edges.get(key) ?? []) if (visit(dep)) return true; visiting.delete(key); done.add(key); return false; };
  return tasks.some((task) => visit(task.key));
};
const revealInNearestScrollOwner = (target: HTMLElement): void => {
  if (typeof window === 'undefined') return;
  let owner = target.parentElement;
  while (owner !== null && owner.tagName !== 'BODY' && owner.tagName !== 'HTML') {
    const style = window.getComputedStyle(owner);
    if ((style.overflowY === 'auto' || style.overflowY === 'scroll') && owner.scrollHeight > owner.clientHeight) {
      const targetRect = target.getBoundingClientRect(); const ownerRect = owner.getBoundingClientRect();
      const viewportTop = ownerRect.top + owner.clientTop; const viewportBottom = viewportTop + owner.clientHeight;
      if (targetRect.top < viewportTop || targetRect.top > viewportBottom) owner.scrollTop += targetRect.top - viewportTop;
      return;
    }
    owner = owner.parentElement;
  }
};

export interface DAGRunsProps { readonly client: HostClient; readonly ready?: HostReady | null; readonly bindings: HostReady['bindings']; readonly onResumeConversation?: (conversationId: string) => Promise<void>; readonly selectedRunId?: string; readonly onSelectRun?: (runId: string) => void; readonly runListObservation?: ReactNode; /** Held by the caller, the disclosure is shown as it was left when Admin is opened again. */ readonly open?: boolean; readonly onOpenChange?: (open: boolean) => void }

export function DAGRuns({ client, ready = null, onResumeConversation, selectedRunId: sharedRunId, onSelectRun, runListObservation, open, onOpenChange }: DAGRunsProps) {
  const [expanded, setExpanded] = useDisclosureOpen(client, 'job_runs', 'admin', false, open, onOpenChange); const [snapshot, setSnapshot] = useState<DAGSnapshot | null>(null); const [config, setConfig] = useState<ConfigView | null>(null);
  const [localRunId, setLocalRunId] = useState(''); const [beforeSequence, setBeforeSequence] = useState<number | undefined>(undefined);
  // Automatic page choices belong to Admin; only an operator choice pins the
  // shared Board/Jobs selection. Older pages must not clear the Board's choice.
  const selectedRunId = beforeSequence === undefined ? (sharedRunId || localRunId) : localRunId;
  const setSelectedRunId = (id: string) => { setLocalRunId(id); onSelectRun?.(id); };
  const [draft, setDraft] = useState<Draft>(() => emptyDraft());
  const [busy, setBusy] = useState<Busy>(null); const [queryBusy, setQueryBusy] = useState(false); const [configBusy, setConfigBusy] = useState(false);
  const [choiceOptions, setChoiceOptions] = useState<readonly ChoiceOption[]>([]); const [choiceBusy, setChoiceBusy] = useState(false); const [choiceError, setChoiceError] = useState<string | null>(null);
  const [queryError, setQueryError] = useState<string | null>(null); const [mutationError, setMutationError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null); const retained = useSyncExternalStore(subscribeRetainedForPage, readRetainedForPage, readRetainedForPage); const [focusRunId, setFocusRunId] = useState<string | null>(null);
  const [childOpenId, setChildOpenId] = useState<string | null>(null); const [childOpenError, setChildOpenError] = useState<string | null>(null);
  const mounted = useRef(true); const querySequence = useRef(0); const mutationSequence = useRef(0); const configSequence = useRef(0);
  const queryInFlight = useRef(false); const configInFlight = useRef(false); const mutationInFlight = useRef(false); const choiceInFlight = useRef(false); const choiceRefreshRequested = useRef(false); const queryContextRef = useRef(''); const mutationContextRef = useRef(''); const runDetailRef = useRef<HTMLElement | null>(null); const inspectRef = useRef<() => void>(() => undefined); const loadConfigRef = useRef<() => void>(() => undefined);
  const attachment = ready?.attachment; const queryKey = [selectedRunId, beforeSequence ?? 0].join(':'); const mutationKey = [ready?.conversation_id ?? '', ready?.conversation_head_id ?? '', ready?.conversation_generation ?? -1, attachment?.attachment_id ?? '', attachment?.attachment_revision ?? -1, selectedRunId, beforeSequence ?? 0].join(':');
  queryContextRef.current = queryKey; mutationContextRef.current = mutationKey;
  const query = useMemo(() => ({ ...(selectedRunId ? { run_id: selectedRunId } : {}), ...(beforeSequence === undefined ? {} : { before_sequence: beforeSequence }), limit: 32 }), [beforeSequence, selectedRunId]);
  const currentRun = snapshot?.run;
  // While collapsed the summary still reads the run list, so its chip agrees with the Board.
  const [peek, setPeek] = useState<DAGSnapshot | null>(null);
  useEffect(() => {
    if (expanded) return;
    let live = true;
    const read = async () => { try { const next = await client.queryDAG({ limit: 32 }); if (live) setPeek(next); } catch { /* the summary stays unread; the bridge logged the cause */ } };
    void read();
    const stop = subscribePushedRead(client, 'dag', async () => { await read(); });
    return () => { live = false; stop(); };
  }, [client, expanded]);
  const peekRun = peek ? newestRun(peek.runs) : undefined;
  useEffect(() => { if (!focusRunId || currentRun?.run_id !== focusRunId || !runDetailRef.current) return; runDetailRef.current.focus({ preventScroll: true }); revealInNearestScrollOwner(runDetailRef.current); setFocusRunId(null); }, [currentRun, focusRunId]);
  const ownsQuery = useCallback((key: string, token: number) => mounted.current && queryContextRef.current === key && querySequence.current === token, []);
  const ownsMutation = useCallback((token: number) => mounted.current && mutationSequence.current === token, []);
  const ownsConfig = useCallback((key: string, token: number) => mounted.current && queryContextRef.current === key && configSequence.current === token, []);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; querySequence.current += 1; mutationSequence.current += 1; configSequence.current += 1; }; }, []);

  const inspect = useCallback(async () => {
    if (!expanded || queryInFlight.current || mutationInFlight.current) return; const key = queryKey; const token = ++querySequence.current; queryInFlight.current = true; setQueryBusy(true);
    try { const next = await client.queryDAG(query); if (ownsQuery(key, token)) { setQueryError(null); setSnapshot(next); const newest = selectedRunId ? undefined : newestRun(next.runs); if (newest) setLocalRunId(newest.run_id); } }
    catch { /* A failed background read keeps the last observed snapshot; the bridge already logged the cause. */ }
    finally { queryInFlight.current = false; if (mounted.current && querySequence.current === token) setQueryBusy(false); if (mounted.current && queryContextRef.current !== key && expanded && !mutationInFlight.current) inspectRef.current(); }
  }, [client, expanded, ownsQuery, query, queryKey, selectedRunId]);
  const loadConfig = useCallback(async () => {
    if (mutationInFlight.current || configInFlight.current) return; const key = queryKey; const token = ++configSequence.current; configInFlight.current = true; setConfigBusy(true);
    try { const next = await client.readConfig(); if (ownsConfig(key, token)) setConfig(next); }
    catch (cause) { if (ownsConfig(key, token)) setQueryError(errorText(cause)); }
    finally { configInFlight.current = false; if (mounted.current && configSequence.current === token) setConfigBusy(false); if (mounted.current && queryContextRef.current !== key && expanded && !mutationInFlight.current) loadConfigRef.current(); }
  }, [client, expanded, ownsConfig, queryKey]);
  const loadChoices = useCallback(async () => {
    if (mutationInFlight.current) { choiceRefreshRequested.current = true; return; }
    if (choiceInFlight.current) { choiceRefreshRequested.current = true; return; }
    choiceInFlight.current = true;
    setChoiceBusy(true); setChoiceError(null);
    try {
      const topology = await client.readProviderTopology();
      const projection = await routeModelChoices(client, topology);
      const choices: ChoiceOption[] = projection.options.map((row) => ({
        key: row.manual ? `manual:${choiceKey(row.choice)}` : choiceKey(row.choice),
        label: row.label, choice: row.choice, ...(row.manual ? { manual: true } : {}),
      }));
      setChoiceOptions(choices);
      if (projection.errors.length > 0) setChoiceError(`Some route inventories failed: ${projection.errors.join('; ')}`);
      else if (choices.length === 0) setChoiceError('No route reply supplied the exact credential generation. Refresh route models; if listing still cannot return route coordinates, the host cannot safely admit an exact route choice.');
    } catch (cause) { setChoiceOptions([]); setChoiceError(errorText(cause)); }
    finally { choiceInFlight.current = false; setChoiceBusy(false); if (choiceRefreshRequested.current) { choiceRefreshRequested.current = false; window.setTimeout(() => { void loadChoices(); }, 0); } }
  }, [client]);
  useEffect(() => {
    if (!expanded) return;
    return subscribeProviderModelInvalidation(() => { void loadChoices(); });
  }, [expanded, loadChoices]);
  inspectRef.current = () => { void inspect(); };
  loadConfigRef.current = () => { void loadConfig(); };
  useEffect(() => { if (!expanded) return; setQueryError(null); loadConfigRef.current(); void loadChoices(); const stop = subscribePushedRead(client, 'dag', async () => { inspectRef.current(); }); return stop; }, [client, expanded, loadChoices, queryKey]);
  useEffect(() => { if (expanded) setSnapshot(null); }, [queryKey, expanded]);

  const validate = useCallback((): string | null => {
    if (!ready?.attachment || ready.attachment.closed) return 'An open attached parent conversation is required.';
    if (!ready.conversation_id || !ready.conversation_head_id || ready.conversation_generation < 0) return 'The parent conversation coordinates are unavailable.';
    if (!draft.title.trim() || [...draft.title].length > 200) return 'Enter a run title of 1 to 200 characters.';
    if (!draft.parent_route_model) return 'Choose a parent route and model.';
    if (draft.tasks.length < 1 || draft.tasks.length > 32) return 'Add between 1 and 32 tasks.';
    const keys = new Set<string>(); const agents = new Map((config?.standing_agents ?? []).map((agent) => [agent.standing_agent_id, agent]));
    for (const task of draft.tasks) {
      if (!task.key.trim() || bytes(task.key) > 64) return 'Every task needs a unique key of at most 64 bytes.';
      if (keys.has(task.key)) return `Task key is duplicated: ${task.key}`; keys.add(task.key);
      if (!task.title.trim()) return `Task ${task.key} needs a title.`;
      if ([...task.title].length > 200) return `Task ${task.key} title is too long.`;
      if (!task.instructions.trim() || bytes(task.instructions) > 64 * 1024) return `Task ${task.key} needs instructions of at most 64 KiB.`;
      if (!agents.get(task.standing_agent_id)?.enabled) return `Task ${task.key} needs an enabled configured standing agent.`;
      if (!task.route_model) return `Task ${task.key} needs a route and model.`;
      if (task.depends_on.includes(task.key) || task.depends_on.some((dep) => !draft.tasks.some((other) => other.key === dep))) return `Task ${task.key} has an invalid dependency.`;
    }
    if (hasCycle(draft.tasks)) return 'Task dependencies cannot contain a cycle.';
    return config ? null : 'Read the current configuration before creating a run.';
  }, [config, draft, ready]);
  const runMutation = useCallback(async (kind: Retained['kind'], payload: DAGCreateCommand | DAGTaskCommand, replayContextKey?: string) => {
    if (mutationInFlight.current || (retained !== null && replayContextKey === undefined)) return;
    const key = replayContextKey ?? mutationKey; const token = ++mutationSequence.current; mutationInFlight.current = true; setBusy(kind); setMutationError(null);
    if (replayContextKey === undefined) setRetainedForPage(kind === 'create' ? { contextKey: key, kind, payload: payload as DAGCreateCommand, held: true } : { contextKey: key, kind, payload: payload as DAGTaskCommand });
    try {
      const reply: DAGMutation = kind === 'create' ? await client.createDAG(payload as DAGCreateCommand) : await client.controlDAG(payload as DAGTaskCommand);
      if (ownsMutation(token)) {
        setRetainedForPage(null); setMutationError(null); mutationInFlight.current = false; setBusy(null);
        if (mutationContextRef.current === key) { setStatus(`${reply.disposition} · receipt ${reply.receipt_id}`); if (kind === 'create') { setFocusRunId(reply.run_id); setBeforeSequence(undefined); setSelectedRunId(reply.run_id); setSnapshot(null); } else inspectRef.current(); }
      }
    } catch (cause) {
      const disposition = classifyDAGMutationFailure(kind, cause);
      const currentRetained = readRetainedForPage();
      if (kind === 'create' && disposition === 'hold' && currentRetained?.kind === 'create' && currentRetained.payload === payload) setRetainedForPage({ contextKey: key, kind, payload: payload as DAGCreateCommand, held: true, reason: errorText(cause) });
      if (ownsMutation(token)) { if (disposition === 'settled') setRetainedForPage(null); setMutationError(errorText(cause)); }
    } finally { mutationInFlight.current = false; if (ownsMutation(token)) setBusy(null); if (choiceRefreshRequested.current && expanded) { choiceRefreshRequested.current = false; window.setTimeout(() => { void loadChoices(); }, 0); } }
  }, [client, expanded, loadChoices, mutationKey, ownsMutation, retained]);
  const submit = useCallback(() => {
    const reason = validate(); if (reason) { setQueryError(reason); return; } if (!config || !ready?.attachment) return;
    const definition: DAGDefinition = { title: draft.title.trim(), tasks: draft.tasks.map((task): DAGTaskSpec => ({ key: task.key, title: task.title, instructions: task.instructions, standing_agent_id: task.standing_agent_id, route_model: task.route_model!, depends_on: task.reviews && !task.depends_on.includes(task.reviews) ? [...task.depends_on, task.reviews] : task.depends_on, ...(task.reviews ? { reviews: task.reviews } : {}) })) };
    void runMutation('create', { attachment_id: ready.attachment.attachment_id, attachment_revision: ready.attachment.attachment_revision, conversation_id: ready.conversation_id, command_id: crypto.randomUUID(), expected_head_id: ready.conversation_head_id, expected_generation: ready.conversation_generation, parent_route_model: draft.parent_route_model!, definition });
  }, [config, draft, ready, runMutation, validate]);
  const retry = useCallback(() => { if (retained && busy === null && !(retained.kind === 'create' && retained.held)) void runMutation(retained.kind, retained.payload, retained.contextKey); }, [busy, retained, runMutation]);
  const control = useCallback((task: DAGTaskSnapshot, action: 'cancel' | 'retry', unknownRetry?: DAGNativeAbandonRetryReceipt | DAGOrdinaryOrphanRetryReceipt) => { if (retained || mutationInFlight.current) return; const attempt = task.attempts.find((item) => item.attempt_id === task.current_attempt_id); if (!attempt) return; const retryFields = unknownRetry === undefined ? {} : ('abandon_receipt_id' in unknownRetry ? { acknowledge_unknown_outcome: true, native_abandon_receipt_id: unknownRetry.abandon_receipt_id, expected_source_operation_id: unknownRetry.source_operation_id } : { acknowledge_unknown_outcome: true, orphan_release_receipt_id: unknownRetry.orphan_release_receipt_id, expected_source_operation_id: unknownRetry.source_operation_id }); void runMutation('control', { command_id: crypto.randomUUID(), action, run_id: currentRun?.run_id ?? '', task_id: task.task_id, expected_attempt_id: attempt.attempt_id, ...retryFields }); }, [currentRun, retained, runMutation]);
  const openChild = useCallback(async (conversationId: string) => {
    if (!onResumeConversation || childOpenId !== null || conversationId === '') return;
    setChildOpenId(conversationId); setChildOpenError(null);
    try { await onResumeConversation(conversationId); setStatus(`Opened child conversation ${conversationId}.`); }
    catch (cause) { setChildOpenError(errorText(cause)); }
    finally { if (mounted.current) setChildOpenId(null); }
  }, [childOpenId, onResumeConversation]);
  const updateTask = (index: number, patch: Partial<DraftTask>) => setDraft((previous) => ({ ...previous, tasks: previous.tasks.map((task, item) => item === index ? { ...task, ...patch } : task) }));
  const removeTask = (index: number) => setDraft((previous) => ({ ...previous, tasks: previous.tasks.filter((_, item) => item !== index).map((task) => ({ ...task, depends_on: task.depends_on.filter((dep) => dep !== previous.tasks[index]?.key), reviews: task.reviews === previous.tasks[index]?.key ? '' : task.reviews })) }));
  const older = useCallback(() => { if (snapshot?.has_more && snapshot.next_before_sequence !== undefined) { setFocusRunId(null); setLocalRunId(''); setBeforeSequence(snapshot.next_before_sequence); setSnapshot(null); } }, [snapshot]);
  const newest = useCallback(() => { if (beforeSequence !== undefined) { setFocusRunId(null); setSelectedRunId(''); setBeforeSequence(undefined); setSnapshot(null); } }, [beforeSequence]);
  const error = mutationError ?? queryError; const state = currentRun?.state ? indicatorFor(currentRun.state) : error ? stateFor('failed') : queryBusy ? stateFor('loading') : peekRun ? indicatorFor(peekRun.state) : peek ? stateFor('empty') : stateFor('no-data');
  return <details className="dagRuns" open={expanded} onToggle={(event) => { const next = event.currentTarget.open; setExpanded(next); if (!next) setFocusRunId(null); }}>
    <summary className="dagRuns__summary"><span>Job runs</span>{!currentRun && peek && <span className="dagRuns__peek">{peekRun ? `${peek.runs.length}${peek.has_more ? '+' : ''} on this page · newest` : 'none yet'}</span>}<StatusIndicator state={state} /></summary>
    <div className="dagRuns__body">
      <p className="dagRuns__intro">Read-only run state comes from the durable job files. Create, cancel, and retry are explicit actions; a cancel request does not mean the attempt is cancelled.</p>
      {runListObservation}
      {error && <p className="dagRuns__error" role="alert"><CodedMessage text={error} /></p>}{childOpenError && <p className="dagRuns__error" role="alert"><CodedMessage text={childOpenError} /></p>}{status && <p className="dagRuns__status" role="status">{status}</p>}
      <div className="dagRuns__toolbar"><button type="button" onClick={() => { inspectRef.current(); loadConfigRef.current(); }} disabled={queryBusy || busy !== null}>Refresh runs</button><button type="button" onClick={newest} disabled={queryBusy || busy !== null || beforeSequence === undefined}>Newest runs</button><button type="button" onClick={older} disabled={queryBusy || busy !== null || !snapshot?.has_more}>Older runs</button><label>Run<select value={selectedRunId} onChange={(event) => { setFocusRunId(null); setSelectedRunId(event.target.value); }} disabled={busy !== null || !snapshot}><option value="">Choose a run</option>{snapshot?.runs.map((run) => <option key={run.run_id} value={run.run_id}>{run.title || run.run_id} · {run.state}</option>)}</select></label></div>
      {!snapshot ? <p className="dagRuns__empty">{queryBusy ? 'Reading durable job runs…' : 'No job snapshot read yet.'}</p> : snapshot.runs.length === 0 ? <p className="dagRuns__empty">No job runs observed for this operator.</p> : currentRun === undefined ? <p className="dagRuns__empty">Choose a run to inspect its tasks.</p> : <RunDetail client={client} run={currentRun} busy={busy} retained={retained} contextKey={mutationKey} focusRef={runDetailRef} onControl={control} onOpenChild={openChild} childOpenId={childOpenId} childOpenAvailable={onResumeConversation !== undefined} />}
      <CreateForm draft={draft} config={config} choices={choiceOptions} choiceBusy={choiceBusy} choiceError={choiceError} ready={ready} busy={busy} configBusy={configBusy} retained={retained} contextKey={mutationKey} onRefreshChoices={() => void loadChoices()} onChange={setDraft} onTask={updateTask} onRemove={removeTask} onSubmit={submit} onRetry={retry} />
    </div>
  </details>;
}

function RunDetail({ client, run, busy, retained, contextKey, focusRef, onControl, onOpenChild, childOpenId, childOpenAvailable }: { client: HostClient; run: NonNullable<DAGSnapshot['run']>; busy: Busy; retained: Retained | null; contextKey: string; focusRef: FocusRef; onControl: (task: DAGTaskSnapshot, action: 'cancel' | 'retry', unknownRetry?: DAGNativeAbandonRetryReceipt | DAGOrdinaryOrphanRetryReceipt) => void; onOpenChild: (conversationId: string) => Promise<void>; childOpenId: string | null; childOpenAvailable: boolean }) {
  const taskById = useMemo(() => new Map(run.tasks.map((task) => [task.task_id, task])), [run.tasks]);
  return <section ref={focusRef} tabIndex={-1} className="dagRuns__detail" aria-label={`Job run ${run.title || run.run_id}`}>
    <div className="dagRuns__taskHeading"><StatusIndicator state={indicatorFor(run.state)} /><strong>{run.title || 'Untitled run'}</strong><span>revision {run.revision}</span></div>
    <p className="dagRuns__ids">Run {run.run_id} · parent {run.parent.conversation_id} · {run.parent_route_model ? `route ${run.parent_route_model.route_instance_id} · model ${run.parent_route_model.vendor_model_id} · ${run.parent_route_model.execution_mode}` : `legacy binding ${run.parent_binding.model_binding_id}`}</p>
    {run.tasks.map((task) => <TaskRow key={task.task_id} client={client} task={task} taskById={taskById} busy={busy} retained={retained} contextKey={contextKey} onControl={onControl} onOpenChild={onOpenChild} childOpenId={childOpenId} childOpenAvailable={childOpenAvailable} />)}
    <details className="dagRuns__logs"><summary>Recent transition log ({run.logs.length})</summary>
      {run.logs.length === 0 ? <p className="dagRuns__empty">No transition entries observed.</p> : run.logs.slice(0, 100).map((entry) => <p className="dagRuns__ids" key={`${entry.sequence}:${entry.event}`}>#{entry.sequence} · {entry.event} · task {entry.task_id || 'run'} · attempt {entry.attempt_id || 'none'}{entry.reason ? ` · ${entry.reason}` : ''}</p>)}
      {run.logs_pruned_through > 0 && <p className="dagRuns__ids">Earlier entries are pruned through sequence {run.logs_pruned_through}.</p>}
    </details>
  </section>;
}
function TaskRow({ client, task, taskById, busy, retained, contextKey, onControl, onOpenChild, childOpenId, childOpenAvailable }: { client: HostClient; task: DAGTaskSnapshot; taskById: ReadonlyMap<string, DAGTaskSnapshot>; busy: Busy; retained: Retained | null; contextKey: string; onControl: (task: DAGTaskSnapshot, action: 'cancel' | 'retry', unknownRetry?: DAGNativeAbandonRetryReceipt | DAGOrdinaryOrphanRetryReceipt) => void; onOpenChild: (conversationId: string) => Promise<void>; childOpenId: string | null; childOpenAvailable: boolean }) {
  const attempt = task.attempts.find((item) => item.attempt_id === task.current_attempt_id);
  const localResult = localAbandonResult(attempt);
  const [acknowledgedUnknown, setAcknowledgedUnknown] = useState(false);
  useEffect(() => { setAcknowledgedUnknown(false); }, [attempt?.attempt_id, localResult?.source.receipt_id]);
  const unknownRetry = localResult === undefined || attempt === undefined ? undefined : localResult.source.kind === 'native_local_abandon'
    ? { source_attempt_id: attempt.attempt_id, source_operation_id: localResult.source.operation_id, abandon_receipt_id: localResult.source.receipt_id, acknowledge_unknown_outcome: true as const }
    : { source_attempt_id: attempt.attempt_id, source_operation_id: localResult.source.operation_id, orphan_release_receipt_id: localResult.source.receipt_id, acknowledge_unknown_outcome: true as const };
  const canCancel = attempt !== undefined && ['pending', 'ready', 'running', 'held'].includes(attempt.state) && !attempt.cancel_requested;
  const canRetry = localResult === undefined && attempt !== undefined && ['failed', 'cancelled'].includes(attempt.state);
  const locked = busy !== null || retained !== null;
  return <article className="dagRuns__task">
    <div className="dagRuns__taskHeading"><StatusIndicator state={indicatorFor(task.state)} /><strong>{task.spec.title || task.spec.key}</strong><span>{task.state}</span></div>
    <p title={task.reason || undefined}>{task.reason ? reasonText(task.reason) : (attempt?.cancel_requested ? 'Cancellation requested; waiting for the source-backed outcome.' : 'No additional task reason observed.')}</p>
    <p className="dagRuns__ids">Task {task.task_id} · key {task.spec.key} · current attempt {task.current_attempt_id || 'none'}</p>
    <div className="dagRuns__actions">{canCancel && <button type="button" onClick={() => onControl(task, 'cancel')} disabled={locked}>Cancel attempt</button>}{canRetry && <button type="button" onClick={() => onControl(task, 'retry')} disabled={locked}>Retry {attempt.state} attempt</button>}</div>
    {unknownRetry && <UnknownOutcomeRetryCard retry={unknownRetry} acknowledged={acknowledgedUnknown} locked={locked} onAcknowledge={setAcknowledgedUnknown} onRetry={() => onControl(task, 'retry', unknownRetry)} />}
    {attempt?.operation_id && <WorkerControlsDisclosure client={client} operationId={attempt.operation_id} terminal={['completed', 'failed', 'cancelled'].includes(attempt.state) || localResult !== undefined} />}
    <details><summary>Attempts, dependencies, and source IDs ({task.attempts.length})</summary>
      {task.attempts.map((item) => <AttemptDetail key={item.attempt_id} attempt={item} isCurrent={item.attempt_id === attempt?.attempt_id} taskById={taskById} onOpenChild={onOpenChild} childOpenId={childOpenId} childOpenAvailable={childOpenAvailable} />)}
    </details>
  </article>;
}
function AttemptDetail({ attempt, isCurrent, taskById, onOpenChild, childOpenId, childOpenAvailable }: { attempt: DAGTaskSnapshot['attempts'][number]; isCurrent: boolean; taskById: ReadonlyMap<string, DAGTaskSnapshot>; onOpenChild: (conversationId: string) => Promise<void>; childOpenId: string | null; childOpenAvailable: boolean }) {
  const childID = attempt.child.conversation_id;
  const localResult = localAbandonResult(attempt);
  return <div className="dagRuns__attempt"><p className="dagRuns__ids">Attempt {attempt.attempt_id} · ordinal {attempt.ordinal} · {attempt.state} · operation {attempt.operation_id || 'unavailable'} · work origin {attempt.work_origin_id || 'unavailable'} · child receipt {attempt.child_receipt_id || 'unavailable'} · config {attempt.config_revision}</p>
    <p className="dagRuns__ids">Child {childID || 'unavailable'} · head {attempt.child.head_id || 'unavailable'} · created {attempt.created_at}</p>
    <div className="dagRuns__actions"><button type="button" onClick={() => { if (childID) void onOpenChild(childID); }} disabled={!childID || !childOpenAvailable || childOpenId !== null} aria-label={!childID ? 'Open child conversation unavailable' : childOpenId === childID ? `Opening child conversation ${childID}` : `Open child conversation ${childID}`}>{childOpenId === childID ? 'Opening child conversation…' : 'Open child conversation'}</button></div>
    {attempt.cancel_requested && <p className="dagRuns__ids">Cancel requested{attempt.cancel_response ? ` · response ${attempt.cancel_response}` : ''}</p>}
    {attempt.worktree && <p className="dagRuns__ids">Worktree {attempt.worktree.state} · branch {attempt.worktree.branch}{attempt.worktree.proposal_id ? ` · changeset ${attempt.worktree.proposal_id}` : ''}{attempt.worktree.error ? ` · ${attempt.worktree.error}` : ''}</p>}
    <ReviewEvidence attempt={attempt} className="dagRuns__ids" />
    {attempt.reports && attempt.reports.length > 0 && <section aria-label="Worker reports"><h5>Worker reports</h5><ul className="dagRuns__reports">{attempt.reports.map((report) => <li key={report.sequence}><strong>{report.kind === 'completed' ? 'Completed' : 'Suggested next'}</strong> · {report.created_at}<br />{report.text}</li>)}</ul></section>}
    {attempt.dependencies.length > 0 && <p className="dagRuns__ids">Dependencies: {attempt.dependencies.map((dependency) => `${taskById.get(dependency.task_id)?.spec.key || dependency.task_id} → attempt ${dependency.attempt_id} · result ${dependency.result_id} · receipt ${dependency.receipt_id}`).join('; ')}</p>}
    {localResult && !isCurrent && <div className="dagRuns__warning" role="status"><div className="dagRuns__taskHeading"><StatusIndicator state={stateFor('cancelled')} /><strong>Local request abandoned</strong><span>Remote outcome not observed</span></div><p>No dependency success or provider completion is inferred from this retained result.</p><p className="dagRuns__ids">Source operation {localResult.source.operation_id} · {localResult.source.kind === 'native_local_abandon' ? 'abandonment' : 'ordinary release'} receipt {localResult.source.receipt_id}</p></div>}
    {attempt.native_abandon_retry && <p className="dagRuns__warning">Native retry linked to source attempt {attempt.native_abandon_retry.source_attempt_id} · source operation {attempt.native_abandon_retry.source_operation_id} · abandonment receipt {attempt.native_abandon_retry.abandon_receipt_id} · unobserved outcome acknowledged.</p>}
    {attempt.ordinary_orphan_retry && <p className="dagRuns__warning">Ordinary retry linked to source attempt {attempt.ordinary_orphan_retry.source_attempt_id} · source operation {attempt.ordinary_orphan_retry.source_operation_id} · release receipt {attempt.ordinary_orphan_retry.orphan_release_receipt_id} · unobserved outcome acknowledged.</p>}
    <p className="dagRuns__ids">Results: {attempt.results.length === 0 ? 'none' : attempt.results.map((result) => `${result.result_id} · ${result.outcome} · ${result.source.kind} · op ${result.source.operation_id} · receipt ${result.receipt_id}`).join('; ')}</p>
  </div>;
}

function UnknownOutcomeRetryCard({ retry, acknowledged, locked, onAcknowledge, onRetry }: { retry: DAGNativeAbandonRetryReceipt | DAGOrdinaryOrphanRetryReceipt; acknowledged: boolean; locked: boolean; onAcknowledge: (value: boolean) => void; onRetry: () => void }) {
  const native = 'abandon_receipt_id' in retry;
  const receipt = native ? retry.abandon_receipt_id : retry.orphan_release_receipt_id;
  return <div className="dagRuns__warning" role="status"><div className="dagRuns__taskHeading"><StatusIndicator state={stateFor('cancelled')} /><strong>Local request abandoned</strong><span>Remote outcome not observed</span></div><p>The original {native ? 'native' : 'ordinary'} task was abandoned locally. No dependency success or provider completion is inferred.</p><details><summary>{native ? 'Abandonment' : 'Release'} receipt</summary><p className="dagRuns__ids">Source attempt {retry.source_attempt_id} · source operation {retry.source_operation_id} · receipt {receipt}</p></details><label><input type="checkbox" checked={acknowledged} onChange={(event) => onAcknowledge(event.target.checked)} disabled={locked} /> I acknowledge that the remote result and external effects may remain unobserved.</label><div className="dagRuns__actions"><button type="button" onClick={onRetry} disabled={locked || !acknowledged}>Retry as new task</button></div></div>;
}

export function CreateForm({ draft, config, choices, choiceBusy, choiceError, ready, busy, configBusy, retained, contextKey, onRefreshChoices, onChange, onTask, onRemove, onSubmit, onRetry }: { draft: Draft; config: ConfigView | null; choices: readonly ChoiceOption[]; choiceBusy: boolean; choiceError: string | null; ready: HostReady | null; busy: Busy; configBusy: boolean; retained: Retained | null; contextKey: string; onRefreshChoices: () => void; onChange: (draft: Draft) => void; onTask: (index: number, patch: Partial<DraftTask>) => void; onRemove: (index: number) => void; onSubmit: () => void; onRetry: () => void }) {
  const parent = ready?.attachment && !ready.attachment.closed ? `${ready.standing_agent_id} · conversation ${ready.conversation_id} · head ${ready.conversation_head_id} · generation ${ready.conversation_generation}` : 'No open attached parent conversation.';
  const editingLocked = busy !== null || configBusy; const freshMutationLocked = editingLocked || retained !== null;
  return <section className="dagRuns__create"><h3>Create job run</h3><label>Run title<input value={draft.title} maxLength={200} onChange={(event) => onChange({ ...draft, title: event.target.value })} disabled={editingLocked} /></label><RouteModelField label="Parent account, route, model, and mode" value={draft.parent_route_model} choices={choices} disabled={editingLocked || choiceBusy} onChange={(choice) => onChange({ ...draft, parent_route_model: choice })} /><p className="dagRuns__parent">Attached parent identity: {parent}</p><p className="dagRuns__ids">The selected account, route, model, payer, and mode are retained. Model IDs outside the route list are sent explicitly; provider acceptance or failure appears on the task.</p>{choiceError && <p className="dagRuns__warning" role="status">{choiceError}</p>}<div className="dagRuns__actions"><button type="button" onClick={onRefreshChoices} disabled={choiceBusy || editingLocked}>{choiceBusy ? 'Loading route choices…' : 'Refresh route choices'}</button></div>{retained && <p className="dagRuns__warning" role="status">{retained.kind === 'create' && retained.held ? <>Run creation needs attention. {retained.reason && <><CodedMessage text={retained.reason} /> </>}Check the saved run state before trying again; this request remains on hold for its original scope ({retainedScope(retained)}).</> : <>An unresolved {retained.kind} is retained for its original scope ({retainedScope(retained)}). Retry last action replays its exact command and coordinates.</>}</p>}{draft.tasks.map((task, index) => <TaskEditor key={index} task={task} index={index} draft={draft} config={config} choices={choices} locked={editingLocked} onTask={onTask} onRemove={onRemove} />)}<div className="dagRuns__actions"><button type="button" onClick={() => onChange({ ...draft, tasks: [...draft.tasks, emptyTask()] })} disabled={editingLocked || draft.tasks.length >= 32}>Add task</button><button type="button" onClick={onSubmit} disabled={freshMutationLocked}>Create run</button>{retained && !(retained.kind === 'create' && retained.held) && <button type="button" onClick={onRetry} disabled={editingLocked}>Retry last action{retained.contextKey === contextKey ? '' : ' (original scope)'}</button>}</div></section>;
}

function RouteModelField({ label, value, choices, disabled, onChange }: { label: string; value: HeartbeatChoice | null; choices: readonly ChoiceOption[]; disabled: boolean; onChange: (choice: HeartbeatChoice | null) => void }) {
  const [model, setModel] = useState('');
  const [manualKey, setManualKey] = useState('');
  const selectedKey = manualKey || (value ? (choices.find((row) => row.choice.account_id === value.account_id && row.choice.route_instance_id === value.route_instance_id && (row.choice.vendor_model_id === value.vendor_model_id || value.explicit_unverified === true && row.manual) && row.choice.execution_mode === value.execution_mode)?.key ?? choiceKey(value)) : '');
  const selected = choices.find((row) => row.key === selectedKey);
  const explicit = () => {
    const id = model.trim(); if (!selected?.manual || !id || id.length > 512 || /[\u0000-\u001f]/.test(id)) return;
    onChange({ ...selected.choice, vendor_model_id: id, explicit_unverified: true }); setModel(''); setManualKey('');
  };
  return <div><label>{label}<select value={selectedKey} onChange={(event) => { const option = choices.find((item) => item.key === event.target.value); setManualKey(option?.manual ? option.key : ''); onChange(option?.manual ? null : option?.choice ?? null); }} disabled={disabled}><option value="">Choose an account, route, model, and mode</option>{choices.map((choice) => <option key={choice.key} value={choice.key} disabled={choice.unavailable !== undefined}>{choice.label}{choice.unavailable ? ` · unavailable: ${choice.unavailable}` : ''}</option>)}</select></label>{selected?.manual && <div><label>Explicit model ID<input value={model} maxLength={512} onChange={(event) => setModel(event.target.value)} disabled={disabled} /></label><button type="button" onClick={explicit} disabled={disabled || !model.trim()}>Use this model ID</button><small>Unverified ID. The provider may accept or reject it when the task runs.</small></div>}</div>;
}
function TaskEditor({ task, index, draft, config, choices, locked, onTask, onRemove }: { task: DraftTask; index: number; draft: Draft; config: ConfigView | null; choices: readonly ChoiceOption[]; locked: boolean; onTask: (index: number, patch: Partial<DraftTask>) => void; onRemove: (index: number) => void }) {
  return <fieldset className="dagRuns__editor"><legend>Task {index + 1}</legend><label>Key<input value={task.key} maxLength={64} onChange={(event) => onTask(index, { key: event.target.value })} disabled={locked} /></label><label>Title<input value={task.title} maxLength={200} onChange={(event) => onTask(index, { title: event.target.value })} disabled={locked} /></label><label>Instructions<textarea value={task.instructions} maxLength={65536} rows={3} onChange={(event) => onTask(index, { instructions: event.target.value })} disabled={locked} /></label><label>Standing agent<select value={task.standing_agent_id} onChange={(event) => onTask(index, { standing_agent_id: event.target.value })} disabled={locked || !config}><option value="">Choose configured agent</option>{config?.standing_agents.filter((agent) => agent.enabled).map((agent) => <option key={agent.standing_agent_id} value={agent.standing_agent_id}>{agent.display_name} · {agent.standing_agent_id}</option>)}</select></label><RouteModelField label="Account, route, model, and mode" value={task.route_model} choices={choices} disabled={locked} onChange={(route_model) => onTask(index, { route_model })} /><fieldset><legend>Dependencies</legend>{draft.tasks.map((other, otherIndex) => otherIndex === index ? null : <label key={otherIndex}><input type="checkbox" checked={task.depends_on.includes(other.key) && other.key !== ''} onChange={(event) => onTask(index, { depends_on: event.target.checked ? [...task.depends_on, other.key] : task.depends_on.filter((key) => key !== other.key) })} disabled={locked || other.key === ''} />{other.key || 'Unnamed task'}</label>)}</fieldset><label>Reviews task (this task is its reviewer)<select value={task.reviews} onChange={(event) => onTask(index, { reviews: event.target.value })} disabled={locked}><option value="">None</option>{draft.tasks.filter((other, otherIndex) => otherIndex !== index && other.key !== '').map((other) => <option key={other.key} value={other.key}>{other.key}</option>)}</select></label><button type="button" onClick={() => onRemove(index)} disabled={locked}>Remove task</button></fieldset>;
}

export default DAGRuns;
