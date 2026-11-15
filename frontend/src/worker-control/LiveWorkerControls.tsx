import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { LiveControlClient, LiveControlInput } from '../bridge/liveControlClient';
import type { LiveControlCommand, LiveControlReceipt, LiveControlResult, LiveControlTarget } from '../bridge/generated/liveControl.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { actionObservationNotice } from '../jobs/jobActionText';
import { stateFor } from '../state-vocab';
import './liveWorkerControls.css';

export interface LiveWorkerControlsProps { readonly client: LiveControlClient; readonly operationId: string; readonly label?: string; readonly terminal?: boolean }
type View = { operation: string; target?: LiveControlTarget; receipts?: readonly LiveControlReceipt[]; liveError?: string; historyError?: string; refreshing: boolean };
type Retained = { input: LiveControlInput; command?: LiveControlCommand; waiting: boolean; needsRead: boolean };
const settled = (command?: LiveControlCommand): boolean => Boolean(command && ['queued', 'delivered', 'acknowledged', 'terminal', 'refused_no_effect', 'rejected', 'detached'].includes(command.state));
const timeText = (value?: string): string => !value || value.startsWith('0001-') ? 'Not observed' : value;

function observation(action: string, result?: LiveControlResult, state?: string): string {
  if (result?.detach && state === 'detached') {
    const identity = actionObservationNotice(result.detach.action);
    return `Foreground job detached; the retained job receipt is available below.${identity ? ` ${identity}` : ''}`;
  }
  if (result?.no_effect && result.terminal_observed) return 'Finished before control; no effect from this command.';
  if (result?.terminal_observed) return `Turn ended${result.terminal_status ? `: ${result.terminal_status}` : '; status unavailable'}.`;
  if (result?.no_effect || state === 'refused_no_effect') return 'Control refused; no effect recorded.';
  if (result?.acknowledged) return action === 'steer' ? 'Correction acknowledged; behavior is not verified.' : 'Interrupt acknowledged; terminal outcome not yet observed.';
  if (result?.local_cancellation_requested) return 'Cancellation requested; settlement pending.';
  if (result?.request_handed_off) return state === 'interrupted' ? 'Correction request handoff recorded; its effect was not observed.' : 'Correction handed to a provider request; behavior is not verified.';
  if (state === 'queued') return 'Correction queued for the next safe boundary.';
  if (result?.issued) return 'Control issued; acknowledgement not observed.';
  if (state === 'interrupted') return 'Control was interrupted before its effect was observed. Inspect its retained receipt.';
  if (state === 'rejected') return 'Provider rejected the control.';
  return 'Control recorded; effect and terminal outcome are not established.';
}
function indicator(target?: LiveControlTarget) {
  if (target?.host) {
    if (['provider_request', 'host_tool_round', 'terminal_response_boundary'].includes(target.host.phase)) return stateFor('running');
    if (['accepted', 'stopping'].includes(target.host.phase)) return stateFor('pending');
    return stateFor('unavailable');
  }
  switch (target?.provider.phase) {
    case 'live': return stateFor('running');
    case 'pending_thread': case 'pending_turn': case 'stopping': return stateFor('pending');
    case 'failed': return stateFor('failed');
    case 'terminal': case 'unavailable': return stateFor('unavailable');
    case '': return stateFor('accepted');
    default: return stateFor('unavailable');
  }
}
function phaseText(target?: LiveControlTarget): string {
  if (!target) return 'Live owner unavailable or not yet read.';
  if (target.host) {
    const count = target.host.queued_corrections;
    const queue = count > 0 ? ` ${count} correction${count === 1 ? '' : 's'} queued.` : '';
    const phases: Record<string, string> = { accepted: 'Operation accepted.', provider_request: 'Provider request is running.',
      host_tool_round: 'Worker is running tools.', terminal_response_boundary: 'Worker is finishing a response.',
      stopping: 'Stop is pending; settlement is not yet established.', terminal: 'Operation has ended.' };
    return (phases[target.host.phase] ?? 'Host operation owner is available.') + queue;
  }
  switch (target.provider.phase) {
    case 'live': return 'Native turn is live.';
    case 'pending_thread': return 'Native thread is pending.';
    case 'pending_turn': return 'Native turn is pending.';
    case 'stopping': return 'Stop is pending; settlement is not yet established.';
    case 'terminal': return 'Native turn has ended. Read retained receipts for its outcome.';
    case 'failed': return 'Native owner failed; its state was not observed to completion.';
    case 'unavailable': return 'Native owner is unavailable.';
    default: return 'Host operation owner is available; native controls are unavailable.';
  }
}

export function LiveWorkerControls({ client, operationId, label = 'Worker controls', terminal = false }: LiveWorkerControlsProps) {
  const headingId = useId(); const textId = useId(); const helpId = useId();
  const epoch = useRef(0); const querySerial = useRef(0); const currentOperation = useRef(operationId);
  const retained = useRef(new Map<string, Retained[]>());
  const [, redraw] = useState(0);
  const [view, setView] = useState<View>({ operation: operationId, refreshing: false });
  const [text, setText] = useState(''); const [localError, setLocalError] = useState('');
  const [selectedWaiterId, setSelectedWaiterId] = useState('');
  currentOperation.current = operationId;
  const visible: View = view.operation === operationId ? view : { operation: operationId, refreshing: false };
  const entries = retained.current.get(operationId) ?? [];

  const refresh = useCallback(async () => {
    const token = epoch.current; const serial = ++querySerial.current;
    const current = () => epoch.current === token && currentOperation.current === operationId && querySerial.current === serial;
    if (!operationId) return;
    setView((old) => ({ ...(old.operation === operationId ? old : { operation: operationId }), refreshing: true }));
    // A failed live query cannot erase cold history, and history never needs a
    // successful query or a reconstructed live target.
    await Promise.allSettled([
      client.queryLiveControl(operationId).then((reply) => {
        if (!current()) return;
        setView((old) => ({ ...old, target: reply.error ? undefined : reply.target,
          liveError: reply.error ? 'Live owner could not be qualified. Controls are disabled; retained history remains available.' : undefined }));
      }).catch(() => {
        if (current()) setView((old) => ({ ...old, target: undefined, liveError: 'Live owner could not be read. Refresh to check again; retained history remains available.' }));
      }),
      client.liveControlHistory({ operation_id: operationId, limit: 32 }).then((reply) => {
        if (!current()) return;
        setView((old) => ({ ...old, receipts: reply.receipts ?? old.receipts,
          historyError: reply.error ? 'Retained control history could not be read. Previously read receipts remain below.' : undefined }));
      }).catch(() => {
        if (current()) setView((old) => ({ ...old, historyError: 'Retained control history could not be read. Refresh to check again.' }));
      }),
    ]);
    if (current()) setView((old) => ({ ...old, refreshing: false }));
  }, [client, operationId]);

  useEffect(() => {
    ++epoch.current; setText(''); setLocalError(''); setSelectedWaiterId('');
    setView({ operation: operationId, refreshing: false });
    void refresh();
    return () => { ++epoch.current; ++querySerial.current; };
  }, [operationId, refresh]);

  useEffect(() => {
    if (!terminal) return;
    setView((old) => ({ ...old, target: undefined, liveError: undefined }));
    void refresh();
  }, [refresh, terminal]);

  useEffect(() => {
    const waiters = visible.target?.foreground_waiters ?? [];
    if (!waiters.some((waiter) => waiter.waiter_id === selectedWaiterId)) setSelectedWaiterId('');
  }, [visible.target, selectedWaiterId]);

  const updateEntry = (operation: string, entry: Retained, notify = true) => {
    const old = retained.current.get(operation) ?? [];
    retained.current.set(operation, [...old.filter((item) => item.input.command_id !== entry.input.command_id), entry]);
    if (notify && currentOperation.current === operation) redraw((value) => value + 1);
  };
  const inspect = async (entry: Retained) => {
    const token = epoch.current; const operation = operationId;
    updateEntry(operation, { ...entry, waiting: true });
    try {
      const reply = await client.readLiveControl(entry.input.command_id);
      if (epoch.current !== token || currentOperation.current !== operation) {
        updateEntry(operation, { ...entry, waiting: false, needsRead: true }, false); return;
      }
      if (reply.command && reply.command.target.operation_id !== operation) throw new Error('Wrong operation.');
      updateEntry(operation, { ...entry, command: reply.command ?? entry.command, waiting: false, needsRead: Boolean(reply.error) || !settled(reply.command) });
    } catch {
      updateEntry(operation, { ...entry, waiting: false, needsRead: true }, epoch.current === token);
    }
    if (epoch.current === token && currentOperation.current === operation) void refresh();
  };
  const send = async (action: 'stop' | 'steer' | 'detach') => {
    if (terminal) return;
    const target = visible.target;
    if (!target || target.operation_id !== operationId) return;
    const operation = operationId; const token = epoch.current;
    const old = retained.current.get(operation) ?? [];
    if (old.some((item) => item.input.action === action && (item.waiting || item.needsRead))) return;
    if (action === 'steer' && (!(target.provider.can_steer || target.host?.can_queue_steer) || text.trim() === '' || new TextEncoder().encode(text).length > 65536)) return;
    const selectedWaiter = target.foreground_waiters?.find((waiter) => waiter.waiter_id === selectedWaiterId);
    if (action === 'detach' && !selectedWaiter) return;
    let commandId: string;
    try { commandId = crypto.randomUUID(); } catch { setLocalError('A command identity could not be created. No control was submitted.'); return; }
    const input: LiveControlInput = { command_id: commandId, target, action,
      ...(action === 'steer' ? { text } : {}), ...(action === 'detach' ? { waiter: selectedWaiter } : {}) };
    const entry: Retained = { input, waiting: true, needsRead: true };
    // Retain the exact click before sending. Never mint a replacement command on
    // timeout; reading this command is the only offered recovery action.
    retained.current.set(operation, old.filter((item) => item.waiting || item.needsRead));
    updateEntry(operation, entry); setLocalError('');
    ++querySerial.current; setView((previous) => ({ ...previous, target: undefined, refreshing: false }));
    try {
      const reply = await client.controlLive(input);
      if (epoch.current !== token || currentOperation.current !== operation) {
        updateEntry(operation, { input, waiting: false, needsRead: true }, false); return;
      }
      updateEntry(operation, { input, command: reply.command, waiting: false, needsRead: Boolean(reply.error) || !settled(reply.command) });
    } catch {
      updateEntry(operation, { input, waiting: false, needsRead: true }, epoch.current === token);
    }
    if (epoch.current === token && currentOperation.current === operation) void refresh();
  };

  const target = terminal ? undefined : visible.target; const phase = target?.host?.phase ?? target?.provider.phase;
  const stopLocked = entries.some((item) => item.input.action === 'stop' && (item.waiting || item.needsRead));
  const steerLocked = entries.some((item) => item.input.action === 'steer' && (item.waiting || item.needsRead));
  const detachLocked = entries.some((item) => item.input.action === 'detach' && (item.waiting || item.needsRead));
  const canStop = !terminal && Boolean(target) && !visible.refreshing && !stopLocked && !['terminal', 'stopping', 'failed', 'unavailable'].includes(phase ?? '');
  const canSteer = !terminal && Boolean(target?.provider.can_steer || target?.host?.can_queue_steer) && !visible.refreshing && !steerLocked && !stopLocked;
  const waiters = target?.foreground_waiters ?? [];
  const selectedWaiter = waiters.find((waiter) => waiter.waiter_id === selectedWaiterId);
  const canDetach = !terminal && Boolean(target && selectedWaiter) && !visible.refreshing && !detachLocked && !stopLocked && !['terminal', 'failed', 'unavailable'].includes(phase ?? '');
  const textBytes = new TextEncoder().encode(text).length;
  return <section className="liveWorkerControls" aria-labelledby={headingId}>
    <div className="liveWorkerControls__heading"><h4 id={headingId}>{label}</h4><StatusIndicator state={indicator(target)} /></div>
    <p role="status">{terminal ? (visible.refreshing ? 'The job attempt is terminal; refreshing the exact worker owner.' : 'The job attempt is terminal; live controls are disabled.') : phaseText(target)}</p>
    {visible.liveError && <p className="liveWorkerControls__notice">{visible.liveError}</p>}
    {localError && <p role="alert"><CodedMessage text={localError} /></p>}
    <div className="liveWorkerControls__actions">
      <button type="button" onClick={() => void refresh()} disabled={!operationId || visible.refreshing}>{visible.refreshing ? 'Refreshing…' : 'Refresh controls and history'}</button>
      <button type="button" onClick={() => void send('stop')} disabled={!canStop}>Request Stop</button>
      <button type="button" onClick={() => void send('detach')} disabled={!canDetach}>Detach selected foreground job</button>
    </div>
    <p id={helpId} title="Detach releases one selected foreground job to continue after this worker view ends. Even a single waiter must be selected explicitly. Stop requests cancellation; it does not prove the worker has stopped.">Detach lets one selected job keep running after this view.</p>
    <label htmlFor={`${headingId}-waiter`}>Foreground job to detach</label>
    <select id={`${headingId}-waiter`} value={selectedWaiterId} onChange={(event) => setSelectedWaiterId(event.target.value)} disabled={visible.refreshing || waiters.length === 0} aria-describedby={helpId}>
      <option value="">Select a foreground job</option>
      {waiters.map((waiter) => <option key={waiter.waiter_id} value={waiter.waiter_id}>{waiter.job_id} · attempt {waiter.job_attempt_id} · waiter {waiter.waiter_id}</option>)}
    </select>
    {waiters.length === 0 && <p>No active foreground waiter is currently qualified for this operation.</p>}
    <label htmlFor={textId}>Worker correction</label>
    <textarea id={textId} value={text} rows={3} maxLength={65536} onChange={(event) => setText(event.target.value)} disabled={!canSteer} />
    <p>{canSteer ? `${textBytes} / 65536 bytes. ${target?.host?.can_queue_steer ? 'Correction waits for a safe tool or response boundary.' : 'Correction targets the current native turn.'} Delivery does not prove it was followed.` : 'Steering is unavailable in the current observation. Refresh to check the current owner.'}</p>
    <button type="button" onClick={() => void send('steer')} disabled={!canSteer || text.trim() === '' || textBytes > 65536}>Send correction</button>
    {entries.map((entry) => <div className="liveWorkerControls__receipt" key={entry.input.command_id}>
      <p role="status">{entry.waiting ? `${entry.input.action === 'steer' ? 'Correction' : entry.input.action === 'detach' ? 'Detach' : 'Stop'} request pending. Refresh to inspect current capabilities.` : observation(entry.input.action, entry.command?.result, entry.command?.state)}</p>
      {entry.needsRead && !entry.waiting && <p>The command needs inspection before another {entry.input.action} request. No automatic retry was sent.</p>}
      <button type="button" onClick={() => void inspect(entry)} disabled={entry.waiting}>Read saved command</button>
      <details><summary>Command and receipt details</summary><p>Command {entry.input.command_id}</p>{entry.command && <ReceiptDetail item={entry.command} />}</details>
    </div>)}
    <details className="liveWorkerControls__history"><summary>Retained control receipts ({visible.receipts?.length ?? 'not read'})</summary>
      {visible.historyError && <p role="alert"><CodedMessage text={visible.historyError} /></p>}
      {visible.receipts?.length === 0 && <p>No control receipts observed for this operation.</p>}
      {!visible.receipts && <p>History has not been read successfully. It can be read even when the live owner is unavailable.</p>}
      {visible.receipts?.map((item) => <article className="liveWorkerControls__receipt" key={item.command_id}><p><strong>{item.action}</strong> · {observation(item.action, item.result, item.state)}</p><ReceiptDetail item={item} /></article>)}
    </details>
  </section>;
}

function ReceiptDetail({ item }: { item: LiveControlCommand | LiveControlReceipt }) {
  const result = item.result;
  return <><dl><dt>Recorded state</dt><dd>{item.state}</dd><dt>Receipt</dt><dd>{item.receipt_id}</dd><dt>Command</dt><dd>{item.command_id}</dd><dt>Operation</dt><dd>{item.target.operation_id}</dd><dt>Usage attempt</dt><dd>{item.target.usage_attempt_id}</dd><dt>Created</dt><dd>{timeText(item.created_at)}</dd><dt>Updated</dt><dd>{timeText(item.updated_at)}</dd><dt>Finished</dt><dd>{timeText('finished_at' in item ? item.finished_at : result?.finished_at)}</dd></dl>
    {item.waiter && <dl><dt>Selected job</dt><dd>{item.waiter.job_id}</dd><dt>Job attempt</dt><dd>{item.waiter.job_attempt_id}</dd><dt>Waiter</dt><dd>{item.waiter.waiter_id}</dd><dt>Waiter revision</dt><dd>{item.waiter.revision}</dd></dl>}
    {result && <p>Local cancellation requested: {result.local_cancellation_requested ? 'yes' : 'no'} · Issued: {result.issued ? 'yes' : 'no'} · Acknowledged: {result.acknowledged ? 'yes' : 'no'} · Terminal observed: {result.terminal_observed ? 'yes' : 'no'} · No effect: {result.no_effect ? 'yes' : 'no'}{result.reason ? ` · Reason: ${result.reason}` : ''}</p>}
    {result?.failure && <p role="status">{result.failure.message} ({result.failure.source}: {result.failure.code})</p>}
    {result?.prior_failure && <p>Earlier control observation: {result.prior_failure.message} ({result.prior_failure.source}: {result.prior_failure.code})</p>}
    {result?.detach && <><p>Detach admission retained for job {result.detach.waiter.job_id}, waiter {result.detach.waiter.waiter_id}.</p>
      {actionObservationNotice(result.detach.action) && <p role="status">{actionObservationNotice(result.detach.action)}</p>}</>}
    {result?.steer_delivery && <dl><dt>Delivery mode</dt><dd>{result.steer_delivery.mode}</dd><dt>Queue order</dt><dd>{result.steer_delivery.queue_sequence}</dd><dt>Queued</dt><dd>{timeText(result.steer_delivery.queued_at)}</dd><dt>Boundary</dt><dd>{result.steer_delivery.boundary ?? 'Not reached'}</dd><dt>Delivery usage attempt</dt><dd>{result.steer_delivery.delivery_usage_attempt_id ?? 'Not admitted'}</dd><dt>Request handoff</dt><dd>{timeText(result.steer_delivery.handed_at)}</dd></dl>}
    {item.text && <details><summary>Retained correction text</summary><p className="liveWorkerControls__text">{item.text}</p></details>}
  </>;
}

export default LiveWorkerControls;
