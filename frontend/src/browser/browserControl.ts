import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { pageHostClient } from '../bridge/client';
import { Schema } from '../bridge/schemas';
import type { BrowserControlEvent, BrowserOwnership } from './browserClient';
import { usesCurrentBrowserTarget, type BrowserControlAction, type BrowserControlOptions } from './browserSchemas';
import { controlResultOf, initialBrowserState, stateEventOf, viewFromEvent, viewFromResult, type BrowserControlResult, type BrowserViewState } from './browserClient';
import { chromeOptionsWire } from './browserDownloadsState';
import { historyRetryError, historyStatusIsFresh } from './browserHistoryState';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
export type { BrowserViewState } from './browserClient';
export interface BrowserControlApi {
  readonly state: BrowserViewState;
  readonly error: string;
  readonly control: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => Promise<BrowserControlResult>;
}
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

const latchStates = new Set(['unknown', 'saved', 'pending', 'failed']);

function normalizedOwner(owner: BrowserOwnership): BrowserOwnership {
  const revision = owner.latch_durability_revision;
  const validRevision = typeof revision === 'number' && Number.isSafeInteger(revision) && revision > 0;
  if (!validRevision || !latchStates.has(owner.latch_durability ?? '')) {
    return { ...owner, latch_durability: 'unknown', latch_durability_revision: 0 };
  }
  return owner;
}

function sameActor(left: BrowserOwnership['owner'], right: BrowserOwnership['owner']): boolean {
  if (left === null || right === null) return left === right;
  return left.operation_id === right.operation_id && left.conversation_id === right.conversation_id
    && left.standing_agent_id === right.standing_agent_id && left.host_id === right.host_id
    && left.endpoint_id === right.endpoint_id && left.attachment_id === right.attachment_id
    && left.attachment_revision === right.attachment_revision && left.accepted_at === right.accepted_at;
}

function sameOwnerIdentity(left: BrowserOwnership, right: BrowserOwnership): boolean {
  return left.revision === right.revision && left.auto_acquire === right.auto_acquire
    && sameActor(left.owner, right.owner) && sameActor(left.previous_owner, right.previous_owner)
    && left.resumable === right.resumable;
}

function mergeOwner(previous: BrowserOwnership, incomingValue: BrowserOwnership): BrowserOwnership {
  const incoming = normalizedOwner(incomingValue);
  if (incoming.revision > previous.revision) {
    if ((incoming.latch_durability_revision ?? 0) <= (previous.latch_durability_revision ?? 0)) {
      // A newer control revision with a missing or reset observation sequence
      // is still usable for control state, but cannot certify persistence.
      return { ...incoming, latch_durability: 'unknown', latch_durability_revision: 0 };
    }
    return incoming;
  }
  if (incoming.revision < previous.revision || !sameOwnerIdentity(previous, incoming)) return previous;

  const stateForward = incoming.state === previous.state
    || (previous.state === 'transition' && (incoming.state === 'human' || incoming.state === 'agent'));
  if (!stateForward) return previous;
  const previousDurabilityRevision = previous.latch_durability_revision ?? 0;
  const incomingDurabilityRevision = incoming.latch_durability_revision ?? 0;
  if (incomingDurabilityRevision > previousDurabilityRevision) return incoming;
  if (previousDurabilityRevision === 0 && incomingDurabilityRevision === 0
    && previous.state === 'transition' && (incoming.state === 'human' || incoming.state === 'agent')) {
    // Older/legacy hosts do not carry the ordering field. Accept the settled
    // control state, but never infer that its preference is durably saved.
    return { ...incoming, latch_durability: 'unknown', latch_durability_revision: 0 };
  }
  return previous;
}

function acceptState(previous: BrowserViewState, next: BrowserViewState): BrowserViewState {
  const sameTarget = previous.target_id !== null && previous.target_id === next.target_id
    && previous.generation === next.generation;
  if (!sameTarget) {
    if (previous.target_id !== null && next.target_id !== null && previous.generation !== null
      && next.generation !== null && next.generation < previous.generation) return previous;
    return { ...next, input_owner: normalizedOwner(next.input_owner) };
  }
  const observationFresh = previous.observation === null || (next.observation !== null
    && next.observation.revision >= previous.observation.revision);
  const inputOwner = mergeOwner(previous.input_owner, next.input_owner);
  const closeFresh = (next.close_revision ?? 0) > (previous.close_revision ?? 0);
  const close = closeFresh ? next.close : previous.close;
  const closeRevision = closeFresh ? next.close_revision : previous.close_revision;
  const ownerFresh = inputOwner !== previous.input_owner;
  const historyStatusFresh = historyStatusIsFresh(previous.history_status, next.history_status); const historyFresh = next.history_status === null ? previous.history_status === null && observationFresh : historyStatusFresh;
  if (!observationFresh && !ownerFresh && !historyStatusFresh && !closeFresh) return previous;
  return { ...(observationFresh ? next : previous), input_owner: inputOwner, close, close_revision: closeRevision,
    history: historyFresh ? next.history : previous.history, history_status: historyStatusFresh ? next.history_status : previous.history_status, history_error: previous.history_error };
}
export function useBrowserControl(): BrowserControlApi {
  const client = useMemo(() => pageHostClient(), []);
  const mounted = useRef(true);
  const [state, setState] = useState<BrowserViewState>(initialBrowserState);
  const [error, setError] = useState('');
  const applyState = useCallback((next: BrowserViewState): void => {
    if (next.keyboard_shortcut) recordDiagnosticMetadata('browser.keyboard.receipt', { receipt_id: next.keyboard_shortcut.receipt_id, key: next.keyboard_shortcut.key, action: next.keyboard_shortcut.action, target_id: next.keyboard_shortcut.target_id, generation: next.keyboard_shortcut.generation, outcome: next.keyboard_shortcut.outcome, error_code: next.keyboard_shortcut.error_code ?? null });
    setState((previous) => acceptState(previous, next));
  }, []);
  useEffect(() => client.subscribeEvents((event) => {
    if (event.schema_version === Schema.BrowserState) applyState(viewFromEvent(stateEventOf(event.payload)));
  }), [applyState, client]);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  /** Applies one control reply to the view. A reply only ever arrives for a request this hook made. */
  const applyReply = useCallback((result: BrowserControlResult, correlation_id: string): void => {
    recordDiagnosticMetadata('browser.control.reply', {
      correlation_id, matched: true,
      action: result.action ?? null, outcome: result.outcome ?? null,
      observation_revision: result.observation?.revision ?? null, document_revision: result.observation?.document_revision ?? null,
    });
    const owner = result.input_owner;
    setState((previous) => result.target_id === previous.target_id && result.generation === previous.generation
      ? { ...previous, input_owner: mergeOwner(previous.input_owner, owner) } : previous);
    const historyStatus = result.history_status, isHistoryRetry = result.action === 'retry_history';
    const history = result.history ?? [];
    const retryFailed = result.outcome === 'rejected' || Boolean(result.error); const retryError = retryFailed && !(result.error_code === 'history_retry_failed' && (historyStatus.read_error || historyStatus.write_error)) ? historyRetryError(result.error_code, result.error) : '';
    setState((previous) => {
      if (result.target_id !== previous.target_id || result.generation !== previous.generation || !historyStatusIsFresh(previous.history_status, historyStatus)) return previous;
      return { ...previous, history_status: historyStatus, history, ...(isHistoryRetry ? { history_error: retryError } : {}) };
    });
    if (result.action === 'state') applyState(viewFromResult(result));
  }, [applyState]);
  /** One control request: the page client owns the correlation, the reply schema and the deadline. */
  const call = useCallback(async (payload: BrowserControlEvent): Promise<BrowserControlResult> => {
    let correlation_id: string | null = null;
    try {
      const result = controlResultOf(await client.request('command', Schema.BrowserControl, { ...payload }, [Schema.BrowserControl], 10_000, (id) => {
        correlation_id = id;
        recordDiagnosticMetadata('browser.control.send', { kind: 'command', correlation_id: id, action: payload.action, target_id: payload.target_id ?? null, generation: payload.generation ?? null });
      }));
      if (mounted.current && correlation_id !== null) applyReply(result, correlation_id);
      return result;
    } catch (cause: unknown) {
      const code = typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : 'unclassified';
      reportActiveUIEvent({ level: 'warn', event: 'browser.control.failed', surface: 'browser', cause: code, fields: { correlation_id, action: payload.action } });
      const text = typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : '';
      throw Object.assign(new Error(text || 'Browser control failed'), { code, correlation_id, schema_version: Schema.BrowserControl });
    }
  }, [applyReply, client]);
  useEffect(() => {
    call({ action: 'state', target_id: '', generation: 0 }).catch(() => undefined);
  }, [call]);
  const control = useCallback(async (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): Promise<BrowserControlResult> => {
    const answerAction = action === 'record_answer_ref' || action === 'close_answer_ref' || action === 'save_answer_palace' || action === 'answer_palace_state'
      || action === 'prepare_answer_prime' || action === 'answer_prime_state';
    const currentOwnerAction = action === 'take_wheel' || action === 'stop_agent';
    const currentTarget = usesCurrentBrowserTarget(action);
    const target_id = currentOwnerAction ? '' : state.target_id ?? ''; const generation = currentOwnerAction ? 0 : state.generation ?? 0;
    if (action !== 'stop' && !currentTarget && !currentOwnerAction && (target_id === '' || state.generation === null)) throw new Error('Browser target is not attached');
    const coordinates = currentTarget ? {} : { target_id, generation, active_tab_id: options?.active_tab_id ?? state.active_tab_id };
    const payload: BrowserControlEvent = action === 'stop' ? { action } : { action, ...coordinates,
    ...(action === 'navigate' || action === 'new_tab' || action === 'new_secure_tab' || action === 'bookmark_remove' || action === 'history_remove' ? { url: url ?? '' } : {}),
      ...(currentTarget || options?.tab_id === undefined ? {} : { tab_id: options.tab_id }),
      ...(options?.pinned === undefined ? {} : { pinned: options.pinned }), ...(options?.to_index === undefined ? {} : { to_index: options.to_index }),
      ...(options?.answer_id === undefined ? {} : { answer_id: options.answer_id }),
      ...(options?.conversation_id === undefined ? {} : { conversation_id: options.conversation_id }),
      ...(options?.request_id === undefined ? {} : { request_id: options.request_id }),
      ...(options?.request_revision === undefined ? {} : { request_revision: options.request_revision }),
      ...(options?.session_save_revision === undefined ? {} : { session_save_revision: options.session_save_revision }),
      ...(options?.secure_session_generation === undefined ? {} : { secure_session_generation: options.secure_session_generation }),
      ...(options?.text === undefined ? {} : { text: options.text }),
      ...(options?.operation_id === undefined ? {} : { operation_id: options.operation_id }),
      ...(options?.observed_url === undefined ? {} : { observed_url: options.observed_url }),
      ...(options?.answer_state === undefined ? {} : { answer_state: options.answer_state }), ...chromeOptionsWire(options) };
    try {
      const result = await call(payload);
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
  }, [state.active_tab_id, state.generation, state.input_owner, state.observation?.document_revision, state.target_id, call]);
  return { state, error, control }; }
export default useBrowserControl;
