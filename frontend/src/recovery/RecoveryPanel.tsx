import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ComposerOperation } from '../shell/composerTypes';
import { contentText } from '../shell/transcriptModel';
import { createRecoveryClient } from './recoveryClient';
import type { RecoveryAttemptView, RecoveryPreviewReply, RecoveryStopReply } from './recoveryWire';
import { useRecoveryInspection } from './useRecoveryInspection';
import './recovery.css';
export interface RecoveryPanelProps {
  readonly client: HostClient;
  readonly ready: HostReady | null;
  readonly operations: readonly ComposerOperation[];
  readonly onAdopted?: () => Promise<void>;
}
function shortId(value: string | undefined): string {
  return value === undefined ? 'attempt not reported' : value.length > 12 ? `${value.slice(0, 8)}…${value.slice(-3)}` : value;
}
function actionAvailable(attempt: RecoveryAttemptView, action: RecoveryAttemptView['available_actions'][number]): boolean {
  return Array.isArray(attempt.available_actions) && attempt.available_actions.includes(action);
}
function modelSummary(attempt: RecoveryAttemptView): string {
  return attempt.route_model?.vendor_model_id || attempt.binding?.vendor_model_id || attempt.binding?.label || 'Model not retained';
}
function routeDetails(attempt: RecoveryAttemptView): string {
  const route = attempt.route_model;
  if (route != null) return [
    `model ${route.vendor_model_id}`, `account ${route.account_id}`, `route ${route.route_type_id}`,
    `instance ${route.route_instance_id}`, `mode ${route.execution_mode}`,
    route.billing_lane_id ? `payer ${route.billing_lane_id}` : '',
  ].filter(Boolean).join(' · ');
  const binding = attempt.binding;
  if (binding == null) return 'Exact provider/account/route identity was not retained.';
  return [
    `account ${binding.account_id || 'unavailable'}`, `route ${binding.route_type_id || 'unavailable'}`,
    binding.route_instance_id ? `instance ${binding.route_instance_id}` : '', `mode ${binding.execution_mode}`,
  ].filter(Boolean).join(' · ');
}
function localInput(attempt: RecoveryAttemptView): string {
  if (!attempt.input_available || attempt.attempted_input === null) return 'Original request not retained by this build';
  const text = contentText(attempt.attempted_input);
  return text === '' ? 'Original request was retained without displayable text' : text;
}
function attemptLabel(attempt: RecoveryAttemptView): string {
  return `${modelSummary(attempt)} · ${shortId(attempt.attempt_operation_id)}`;
}
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
function recoveredText(value: unknown | null): string {
  if (value === null) return 'No recovered response was returned.';
  if (isRecord(value) && Array.isArray(value.blocks)) {
    const parts = value.blocks.flatMap((block) => {
      if (!isRecord(block)) return [];
      if ((block.type === 'text' || block.type === 'reasoning') && typeof block.text === 'string') return [block.text];
      if (block.type === 'tool_use' && isRecord(block.tool_call)) {
        return [`Tool: ${typeof block.tool_call.name === 'string' ? block.tool_call.name : 'unidentified tool'}`];
      }
      if (block.type === 'tool_result' && isRecord(block.tool_result)) {
        const detail = contentText(block.tool_result.content);
        return [block.tool_result.is_error === true ? `Tool error: ${detail}` : `Tool result: ${detail}`];
      }
      if (block.type === 'image') return ['Recovered image content'];
      return [];
    }).filter((part) => part !== '');
    if (parts.length > 0) return parts.join('\n');
  }
  const text = contentText(value);
  return text === '' ? 'Recovered response has no displayable text.' : text;
}
function stopStatus(reply: RecoveryStopReply): string {
  const state = reply.attempt.remote_state || 'not reported';
  if (reply.terminal_notification && state === 'interrupted') return 'Provider turn terminal: interrupted. Continue from the saved conversation when ready.';
  if (reply.terminal_notification && state === 'completed') return 'Provider completed while stop was pending. Preview the completed reply before saving it.';
  if (reply.terminal_notification) return `Provider turn terminal: ${state}.`;
  if (reply.outcome === 'held') return 'Stop held; check provider state before another stop action.';
  if (reply.interrupt_acknowledged) return 'Interrupt acknowledged; terminal provider evidence has not arrived.';
  if (reply.interrupt_requested) return 'Stop requested; waiting for terminal provider evidence.';
  return 'Stop outcome not observed; check provider state before another stop action.';
}
export function RecoveryPanel({ client, ready, operations, onAdopted }: RecoveryPanelProps) {
  const recovery = useMemo(() => createRecoveryClient(client), [client]);
  const [preview, setPreview] = useState<RecoveryPreviewReply | null>(null);
  const [stopReply, setStopReply] = useState<RecoveryStopReply | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [copied, setCopied] = useState<string | null>(null);
  const disclosureChoices = useRef(new Map<string, boolean>());
  const disclosureSync = useRef<{ key: string; open: boolean } | null>(null);
  const [recoveryExpanded, setRecoveryExpanded] = useState(false);
  const busySequence = useRef(0);
  const beginBusy = useCallback((value: string) => {
    const token = ++busySequence.current;
    setBusy(value);
    return token;
  }, []);
  const endBusy = useCallback((token: number) => {
    if (busySequence.current === token) setBusy(null);
  }, []);
  const inspection = useRecoveryInspection({ ready, operations, recovery, pauseAuto: busy !== null });
  const { reply, setReply, error, setError, inspect: inspectRequest, waitForIdle,
    coordinateKey, captureContext, isCurrentContext } = inspection;
  const conversationKey = ready === null ? '' : `${ready.standing_agent_id}:${ready.conversation_id}`;
  useEffect(() => {
    const saved = disclosureChoices.current.get(conversationKey);
    const next = saved ?? false;
    disclosureSync.current = { key: conversationKey, open: next };
    setRecoveryExpanded(next);
  }, [conversationKey]);
  const rememberDisclosure = useCallback((open: boolean) => {
    if (conversationKey === '') return;
    const sync = disclosureSync.current;
    if (sync?.key === conversationKey && sync.open === open) {
      disclosureSync.current = null;
      return;
    }
    disclosureSync.current = null;
    disclosureChoices.current.delete(conversationKey);
    disclosureChoices.current.set(conversationKey, open);
    while (disclosureChoices.current.size > 8) disclosureChoices.current.delete(disclosureChoices.current.keys().next().value ?? '');
    setRecoveryExpanded(open);
  }, [conversationKey]);

  const inspect = useCallback(async (attemptOperationId?: string) => {
    if (ready === null) return;
    const actionContext = captureContext();
    const busyToken = attemptOperationId ?? 'inspect';
    const runToken = beginBusy(busyToken);
    setError(null); setPreview(null); setStopReply(null);
    try {
      const next = await inspectRequest(attemptOperationId);
      if (isCurrentContext(actionContext) && next?.error?.message) setError(next.error.message);
    } catch (cause: unknown) {
      if (isCurrentContext(actionContext)) setError(cause instanceof Error ? cause.message : 'Recovery inspection failed.');
    } finally { endBusy(runToken); }
  }, [beginBusy, captureContext, endBusy, inspectRequest, isCurrentContext, ready, setError]);

  useEffect(() => {
    busySequence.current += 1;
    setBusy(null);
    setPreview(null); setStopReply(null);
  }, [coordinateKey]);

  const continueSaved = useCallback(async (attempt: RecoveryAttemptView) => {
    if (ready === null || !actionAvailable(attempt, 'continue_saved')) return;
    const actionContext = captureContext();
    const runToken = beginBusy(attempt.attempt_operation_id); setError(null);
    try {
      await waitForIdle();
      if (!isCurrentContext(actionContext)) return;
      const next = await recovery.continueSaved({
        command_id: crypto.randomUUID(), conversation_id: ready.conversation_id,
        expected_head_id: ready.conversation_head_id, expected_generation: ready.conversation_generation,
        attempt_operation_id: attempt.attempt_operation_id, observation_id: attempt.observation_id,
      });
      if (!isCurrentContext(actionContext)) return;
      setReply({ conversation_id: next.conversation_id, head_id: next.head_id, generation: next.generation, attempts: [next.attempt], error: next.error });
      if (next.error?.message || next.outcome === 'held') setError(next.error?.message ?? next.attempt.message ?? 'Recovery remains held.');
      else if (isCurrentContext(actionContext)) await inspect();
    } catch (cause: unknown) {
      if (isCurrentContext(actionContext)) setError(cause instanceof Error ? cause.message : 'Recovery action failed.');
    } finally { endBusy(runToken); }
  }, [beginBusy, captureContext, endBusy, inspect, isCurrentContext, ready, recovery, setError, setReply, waitForIdle]);

  const previewCompleted = useCallback(async (attempt: RecoveryAttemptView) => {
    if (ready === null || !actionAvailable(attempt, 'preview_completed')) return;
    const actionContext = captureContext();
    const runToken = beginBusy(`preview:${attempt.attempt_operation_id}`); setError(null);
    try {
      await waitForIdle();
      if (!isCurrentContext(actionContext)) return;
      const next = await recovery.preview({
        conversation_id: ready.conversation_id, expected_head_id: ready.conversation_head_id,
        expected_generation: ready.conversation_generation, attempt_operation_id: attempt.attempt_operation_id,
      });
      if (!isCurrentContext(actionContext)) return;
      setPreview(next);
      if (next.error?.message) setError(next.error.message);
    } catch (cause: unknown) {
      if (isCurrentContext(actionContext)) setError(cause instanceof Error ? cause.message : 'Completed response preview failed.');
    } finally { endBusy(runToken); }
  }, [beginBusy, captureContext, endBusy, isCurrentContext, ready, recovery, setError, waitForIdle]);

  const stopProvider = useCallback(async (attempt: RecoveryAttemptView) => {
    if (ready === null || !actionAvailable(attempt, 'stop_provider')) return;
    const actionContext = captureContext();
    const runToken = beginBusy(`stop:${attempt.attempt_operation_id}`); setError(null);
    try {
      await waitForIdle();
      if (!isCurrentContext(actionContext)) return;
      const next = await recovery.stop({
        command_id: crypto.randomUUID(), conversation_id: ready.conversation_id,
        expected_head_id: ready.conversation_head_id, expected_generation: ready.conversation_generation,
        attempt_operation_id: attempt.attempt_operation_id, observation_id: attempt.observation_id,
      });
      if (!isCurrentContext(actionContext)) return;
      setStopReply(next);
      setReply({ conversation_id: next.conversation_id, head_id: next.head_id, generation: next.generation, attempts: [next.attempt], error: next.error });
      if (next.error?.message || next.outcome === 'held') setError(next.error?.message ?? next.attempt.message ?? 'Stop remains held.');
    } catch (cause: unknown) {
      if (isCurrentContext(actionContext)) setError(cause instanceof Error ? cause.message : 'Stopping the provider turn failed.');
    } finally { endBusy(runToken); }
  }, [beginBusy, captureContext, endBusy, isCurrentContext, ready, recovery, setError, setReply, waitForIdle]);

  const adoptCompleted = useCallback(async (snapshot: RecoveryPreviewReply) => {
    if (ready === null || !snapshot.projection_complete
      || !snapshot.attempt.qualified || !actionAvailable(snapshot.attempt, 'adopt_completed')) return;
    const actionContext = captureContext();
    const runToken = beginBusy(`adopt:${snapshot.snapshot_id}`); setError(null);
    try {
      await waitForIdle();
      if (!isCurrentContext(actionContext)) return;
      const next = await recovery.adopt({
        command_id: crypto.randomUUID(), conversation_id: ready.conversation_id,
        expected_head_id: ready.conversation_head_id, expected_generation: ready.conversation_generation,
        attempt_operation_id: snapshot.attempt.attempt_operation_id,
        observation_id: snapshot.attempt.observation_id, snapshot_id: snapshot.snapshot_id,
      });
      if (!isCurrentContext(actionContext)) return;
      setReply({
        conversation_id: next.conversation_id, head_id: next.head_id, generation: next.generation,
        attempts: [next.attempt], error: next.error,
      });
      setPreview(null);
      if (next.error?.message || next.outcome === 'held') {
        setError(next.error?.message ?? next.attempt.message ?? 'Recovery adoption remains held.');
      } else {
        try { await onAdopted?.(); } catch { if (isCurrentContext(actionContext)) setError('Reply saved, but the transcript refresh did not complete.'); }
      }
    } catch (cause: unknown) {
      if (isCurrentContext(actionContext)) setError(cause instanceof Error ? cause.message : 'Saving the completed reply failed.');
    } finally { endBusy(runToken); }
  }, [beginBusy, captureContext, endBusy, isCurrentContext, onAdopted, ready, recovery, setError, setReply, waitForIdle]);

  const copyInput = useCallback(async (attempt: RecoveryAttemptView) => {
    const text = localInput(attempt);
    if (!attempt.input_available || text.startsWith('Original request')) return;
    try { await navigator.clipboard.writeText(text); setCopied(attempt.attempt_operation_id); }
    catch { setError('The original request could not be copied.'); }
  }, []);

  if (ready === null) return null;
  if (reply === null && error === null) return null;
  if (reply !== null && reply.attempts.length === 0 && error === null) return null;

  const attemptCount = reply?.attempts.length ?? 0;
  const firstAttempt = reply?.attempts[0];
  const firstState = firstAttempt === undefined ? 'state not reported' : [
    firstAttempt.remote_state || 'state not reported',
    firstAttempt.reason_code ? `Hold: ${firstAttempt.reason_code}` : '',
  ].filter(Boolean).join(' · ');
  const summary = attemptCount > 0
    ? `${attemptCount} unresolved ${attemptCount === 1 ? 'attempt' : 'attempts'} · ${firstState}`
    : 'Recovery observation unavailable; details and errors remain below.';

  return (
    <section className="gormlinRecovery" data-recovery-open={recoveryExpanded ? 'true' : 'false'} aria-labelledby="gormlinRecoveryTitle">
      <div className="gormlinRecovery__heading">
        <div><p className="gormlinRecovery__eyebrow">Recovery record</p><h2 id="gormlinRecoveryTitle">{reply?.attempts.length ? 'Unresolved provider attempt' : 'Recovery check unavailable'}</h2></div>
        <button type="button" className="gormlinRecovery__refresh target-size" onClick={() => void inspect()} disabled={busy !== null}>Check all</button>
      </div>
      <p className="gormlinRecovery__summary" role="status">{summary}</p>
      <details className="gormlinRecovery__disclosure" open={recoveryExpanded} onToggle={(event) => rememberDisclosure(event.currentTarget.open)}>
        <summary>Recovery actions and details</summary>
        {reply?.attempts.map((attempt, index) => {
        const input = localInput(attempt);
        const providerCompleted = attempt.remote_state === 'completed'
          && attempt.local_outcome !== 'completed' && attempt.local_outcome !== 'recovered_completed';
        const shownPreview = preview?.attempt.attempt_operation_id === attempt.attempt_operation_id ? preview : null;
        const previewBusy = busy === `preview:${attempt.attempt_operation_id}`;
        const unsupported = shownPreview !== null && Array.isArray(shownPreview.unsupported_item_types) ? shownPreview.unsupported_item_types : [];
        const canAdopt = shownPreview !== null && shownPreview.projection_complete
          && shownPreview.attempt.qualified && actionAvailable(shownPreview.attempt, 'adopt_completed');
        const stopForAttempt = stopReply?.attempt.attempt_operation_id === attempt.attempt_operation_id ? stopReply : null;
        const canStop = actionAvailable(attempt, 'stop_provider') && stopForAttempt === null;
        return (
          <article className="gormlinRecovery__attempt" key={attempt.attempt_operation_id || `attempt-${index}`}>
            <div className="gormlinRecovery__summary"><strong>{attemptLabel(attempt)}</strong><span>{attempt.remote_state || 'not reported'}</span></div>
            <p className="gormlinRecovery__message">{attempt.message || 'Provider state has not been qualified.'}</p>
            {providerCompleted && <p className="gormlinRecovery__notice">Completed at provider; not saved in this conversation</p>}
            <dl className="gormlinRecovery__facts">
              <div><dt>Local outcome</dt><dd>{attempt.local_outcome || 'not reported'}</dd></div>
              <div><dt>Conversation</dt><dd>Saved generation {reply.generation}</dd></div>
              <div><dt>Observed</dt><dd>{attempt.observed_at || 'not observed'}</dd></div>
            </dl>
            <details className="gormlinRecovery__details"><summary>Provider and account details</summary><p>{routeDetails(attempt)}</p><p>Session {attempt.provider_session?.provider_session_id || 'not retained'} · turn {attempt.provider_session?.provider_turn_id || 'not retained'} · tip {attempt.remote_tip_turn_id || 'not observed'}</p></details>
            <div className="gormlinRecovery__input"><span className="gormlinRecovery__inputLabel">Original request</span><p>{input}</p>{attempt.input_available && <button type="button" className="target-size" onClick={() => void copyInput(attempt)}>{copied === attempt.attempt_operation_id ? 'Copied' : 'Copy request'}</button>}</div>
            {attempt.qualified ? <p className="gormlinRecovery__notice">Status: {attempt.remote_state || 'qualified'}</p> : attempt.reason_code && <p className="gormlinRecovery__hold">Hold: {attempt.reason_code}</p>}
            {stopForAttempt && <p className="gormlinRecovery__hold">{stopStatus(stopForAttempt)}</p>}
            <div className="gormlinRecovery__actions">
              {actionAvailable(attempt, 'check_state') && <button type="button" className="target-size" onClick={() => void inspect(attempt.attempt_operation_id)} disabled={busy !== null}>{busy === attempt.attempt_operation_id ? 'Checking…' : 'Check provider state'}</button>}
              {canStop && <button type="button" className="target-size" onClick={() => void stopProvider(attempt)} disabled={busy !== null}>{busy === `stop:${attempt.attempt_operation_id}` ? 'Requesting stop…' : 'Stop provider turn'}</button>}
              {actionAvailable(attempt, 'preview_completed') && <button type="button" className="target-size" onClick={() => void previewCompleted(attempt)} disabled={busy !== null}>{previewBusy ? 'Previewing…' : 'Preview completed reply'}</button>}
              {actionAvailable(attempt, 'continue_saved') && <button type="button" className="target-size" onClick={() => void continueSaved(attempt)} disabled={busy !== null}>{busy === attempt.attempt_operation_id ? 'Continuing…' : 'Continue from saved conversation'}</button>}
            </div>
            {actionAvailable(attempt, 'continue_saved') && <p className="gormlinRecovery__support">Keep this attempt in the recovery record. Your next message starts a new provider context from the saved conversation. The original request will not be sent again.</p>}
            {shownPreview && <div className="gormlinRecovery__preview" aria-live="polite"><div className="gormlinRecovery__previewHeading"><h3>Recovered provider response</h3>{canAdopt && <button type="button" className="target-size gormlinRecovery__adopt" onClick={() => void adoptCompleted(shownPreview)} disabled={busy !== null}>{busy === `adopt:${shownPreview.snapshot_id}` ? 'Saving…' : 'Save completed reply'}</button>}</div><p className="gormlinRecovery__response">{recoveredText(shownPreview.response)}</p>{unsupported.length > 0 && <p className="gormlinRecovery__hold">Save held: unsupported response items: {unsupported.join(', ')}</p>}{!shownPreview.projection_complete && <p className="gormlinRecovery__hold">Save held: the recovered response is incomplete.</p>}{shownPreview.error?.message && <p className="gormlinRecovery__error" role="alert">{shownPreview.error.message}</p>}{canAdopt && <p className="gormlinRecovery__support">No model request will be sent. This saves the qualified recovered response into the current conversation.</p>}</div>}
          </article>
        );
        })}
      </details>
      {error && <p className="gormlinRecovery__error" role="alert">{error}</p>}
    </section>
  );
}

export default RecoveryPanel;
