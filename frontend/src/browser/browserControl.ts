import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createTransport, type FlatEnvelope } from '../bridge/transport';
import { Schema } from '../bridge/schemas';
import type { BrowserControlEvent } from './browserClient';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { controlResultOf, initialBrowserState, stateEventOf, viewFromEvent, viewFromResult, type BrowserControlResult, type BrowserViewState } from './browserClient';
import { chromeOptionsWire } from './browserDownloadsState';
import { historyRetryError, historyStatusIsFresh } from './browserHistoryState';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
export type { BrowserViewState } from './browserClient';
export interface BrowserControlApi {
  readonly state: BrowserViewState;
  readonly error: string;
  readonly control: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => Promise<BrowserControlResult>;
}
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}
function acceptState(previous: BrowserViewState, next: BrowserViewState): BrowserViewState {
  const sameTarget = previous.target_id !== null && previous.target_id === next.target_id
    && previous.generation === next.generation;
  if (!sameTarget) return next;
  const observationFresh = previous.observation === null || (next.observation !== null
    && next.observation.revision >= previous.observation.revision);
  const ownerFresh = next.input_owner.revision >= previous.input_owner.revision;
  const historyStatusFresh = historyStatusIsFresh(previous.history_status, next.history_status); const historyFresh = next.history_status === null ? previous.history_status === null && observationFresh : historyStatusFresh;
  if (!observationFresh && !ownerFresh && !historyStatusFresh) return previous;
  return { ...(observationFresh ? next : previous), input_owner: ownerFresh ? next.input_owner : previous.input_owner,
    history: historyFresh ? next.history : previous.history, history_status: historyStatusFresh ? next.history_status : previous.history_status, history_error: previous.history_error };
}
function uuid(): string { return typeof globalThis.crypto?.randomUUID === 'function' ? globalThis.crypto.randomUUID() : `browser-${Date.now()}-${Math.random().toString(16).slice(2)}`; }
export function useBrowserControl(): BrowserControlApi {
  const transport = useMemo(() => createTransport(), []);
  const pending = useRef(new Map<string, { resolve: (value: BrowserControlResult) => void; reject: (error: Error) => void; timer: ReturnType<typeof setTimeout> }>());
  const [state, setState] = useState<BrowserViewState>(initialBrowserState);
  const [error, setError] = useState('');
  const applyState = useCallback((next: BrowserViewState): void => {
    if (next.keyboard_shortcut) recordDiagnosticMetadata('browser.keyboard.receipt', { receipt_id: next.keyboard_shortcut.receipt_id, key: next.keyboard_shortcut.key, action: next.keyboard_shortcut.action, target_id: next.keyboard_shortcut.target_id, generation: next.keyboard_shortcut.generation, outcome: next.keyboard_shortcut.outcome, error_code: next.keyboard_shortcut.error_code ?? null });
    setState((previous) => acceptState(previous, next));
  }, []);
  useEffect(() => transport.subscribe((env: FlatEnvelope) => {
    if (env.schema_version === Schema.BrowserState) {
      applyState(viewFromEvent(stateEventOf(env.payload)));
      return;
    }
    if (env.schema_version === Schema.BrowserControl) {
      const waiting = env.kind === 'reply' ? pending.current.get(env.correlation_id) : undefined;
      const result = controlResultOf(env.payload);
      recordDiagnosticMetadata('browser.control.reply', {
        kind: env.kind, correlation_id: env.correlation_id, matched: waiting !== undefined,
        action: result.action ?? null, outcome: result.outcome ?? null,
        observation_revision: result.observation?.revision ?? null, document_revision: result.observation?.document_revision ?? null,
      });
      if (env.kind !== 'reply') return;
      if (waiting === undefined) return;
      pending.current.delete(env.correlation_id);
      clearTimeout(waiting.timer);
      const owner = result.input_owner;
      setState((previous) => owner.revision >= previous.input_owner.revision
        && result.target_id === previous.target_id && result.generation === previous.generation
        ? { ...previous, input_owner: owner } : previous);
      const historyStatus = result.history_status, isHistoryRetry = result.action === 'retry_history';
      const history = result.history ?? [];
      const retryFailed = result.outcome === 'rejected' || Boolean(result.error); const retryError = retryFailed && !(result.error_code === 'history_retry_failed' && (historyStatus.read_error || historyStatus.write_error)) ? historyRetryError(result.error_code, result.error) : '';
      setState((previous) => {
        if (result.target_id !== previous.target_id || result.generation !== previous.generation || !historyStatusIsFresh(previous.history_status, historyStatus)) return previous;
        return { ...previous, history_status: historyStatus, history, ...(isHistoryRetry ? { history_error: retryError } : {}) };
      });
      if (result.action === 'state') {
        applyState(viewFromResult(result));
      }
      waiting.resolve(result);
      return;
    }
    if (env.schema_version === Schema.BridgeError && env.kind === 'reply') {
      const waiting = pending.current.get(env.correlation_id);
      if (waiting === undefined) return;
      pending.current.delete(env.correlation_id);
      clearTimeout(waiting.timer);
      const payload = isRecord(env.payload) ? env.payload : {};
      waiting.reject(new Error(typeof payload.message === 'string' ? payload.message : 'Browser control failed'));
    }
  }), [applyState, transport]);
  useEffect(() => () => {
    pending.current.forEach((waiting) => {
      clearTimeout(waiting.timer);
      waiting.reject(new Error('Browser control surface unmounted'));
    });
    pending.current.clear();
  }, []);
  useEffect(() => {
    const correlation_id = uuid();
    recordDiagnosticMetadata('browser.control.send', { kind: 'command', correlation_id, action: 'state' });
    const timer = setTimeout(() => {
      pending.current.delete(correlation_id);
      recordDiagnosticMetadata('browser.control.timeout', { correlation_id, action: 'state' });
    }, 10_000);
    pending.current.set(correlation_id, {
      timer,
      resolve: () => undefined,
      reject: () => undefined,
    });
    const sent = transport.send({
      kind: 'command', schema_version: Schema.BrowserControl, correlation_id,
      payload: { action: 'state', target_id: '', generation: 0 },
    });
    if (!sent.ok) {
      pending.current.delete(correlation_id);
      clearTimeout(timer);
    }
  }, [transport]);
  const control = useCallback(async (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): Promise<BrowserControlResult> => {
    const answerAction = action === 'record_answer_ref' || action === 'close_answer_ref' || action === 'save_answer_palace' || action === 'answer_palace_state'
      || action === 'prepare_answer_prime' || action === 'answer_prime_state';
    const currentOwnerAction = action === 'take_wheel' || action === 'stop_agent';
    const target_id = currentOwnerAction ? '' : state.target_id ?? ''; const generation = currentOwnerAction ? 0 : state.generation ?? 0;
    if (!currentOwnerAction && (target_id === '' || state.generation === null)) throw new Error('Browser target is not attached');
    const correlation_id = uuid();
    const payload: BrowserControlEvent = { action, target_id, generation,
    ...(action === 'navigate' || action === 'new_tab' || action === 'new_secure_tab' || action === 'bookmark_remove' || action === 'history_remove' ? { url: url ?? '' } : {}),
      ...(options?.tab_id === undefined ? {} : { tab_id: options.tab_id }),
      ...(options?.pinned === undefined ? {} : { pinned: options.pinned }), ...(options?.to_index === undefined ? {} : { to_index: options.to_index }),
      ...(options?.answer_id === undefined ? {} : { answer_id: options.answer_id }),
      ...(options?.conversation_id === undefined ? {} : { conversation_id: options.conversation_id }),
      ...(options?.request_id === undefined ? {} : { request_id: options.request_id }),
      ...(options?.operation_id === undefined ? {} : { operation_id: options.operation_id }),
      ...(options?.observed_url === undefined ? {} : { observed_url: options.observed_url }),
      ...(options?.answer_state === undefined ? {} : { answer_state: options.answer_state }), ...chromeOptionsWire(options),
      active_tab_id: options?.active_tab_id ?? state.active_tab_id };
    recordDiagnosticMetadata('browser.control.send', {
      kind: 'command', correlation_id, action, target_id, generation,
    });
    const reply = new Promise<BrowserControlResult>((resolve, reject) => {
      const timer = setTimeout(() => {
        pending.current.delete(correlation_id);
        recordDiagnosticMetadata('browser.control.timeout', { correlation_id, action });
        reject(new Error('Browser control reply timed out'));
      }, 10_000);
      pending.current.set(correlation_id, { resolve, reject, timer });
      const sent = transport.send({ kind: 'command', schema_version: Schema.BrowserControl, correlation_id, payload });
      if (!sent.ok) {
        pending.current.delete(correlation_id);
        clearTimeout(timer);
        reject(new Error('Native Browser host is unavailable'));
      }
    });
    try {
      const result = await reply;
      if (action !== 'retry_history' && !answerAction) {
        if (result.outcome === 'rejected' || result.error) setError(result.error ?? result.error_code ?? 'Browser control rejected');
        else setError('');
      }
      return result;
    } catch (cause: unknown) {
      const message = cause instanceof Error ? cause.message : 'Browser control failed';
      if (action === 'retry_history') setState((previous) => previous.target_id === target_id && previous.generation === generation ? { ...previous, history_error: message } : previous);
      else if (!answerAction) setError(message);
      throw cause;
    }
  }, [state.active_tab_id, state.generation, state.input_owner, state.observation?.document_revision, state.target_id, transport]);
  return { state, error, control }; }
export default useBrowserControl;
