import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createTransport, type FlatEnvelope } from '../bridge/transport';
import { Schema, type BrowserActor, type BrowserAnswerReferencePayload, type BrowserBookmarkPayload, type BrowserHistoryEntryPayload, type BrowserHistoryStatusPayload, type BrowserInputOwnerPayload, type BrowserNavigationReceiptPayload, type BrowserObservationPayload, type BrowserTabPayload } from '../bridge/schemas';
import type { BrowserControlAction, BrowserControlOptions, BrowserControlReplyPayload } from './browserSchemas';
import { readPagePermissions, readPopups, readPageRules, type BrowserPagePermissionPayload, type BrowserPopupPayload, type BrowserPageRulePayload } from './browserPageAccessState'; import { readBrowserKeyboard } from './browserKeyboardState'; import { chromeOptionsWire, readDownloads, readFind, type BrowserDownloadPayload, type BrowserFindPayload } from './browserDownloadsState';
import { historyRetryError, historyStatusIsFresh, readHistory, readHistoryStatus } from './browserHistoryState';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing'; import { readBrowserSourceProgress } from './browserSourceProgress';
export interface BrowserViewState {
  readonly attached: boolean;
  readonly target_id: string | null;
  readonly generation: number | null;
  readonly url?: string;
  readonly title?: string;
  readonly reason?: string;
  readonly error?: string;
  readonly loading: boolean;
  readonly can_go_back: boolean;
  readonly can_go_forward: boolean;
  readonly observation: BrowserObservationPayload | null;
  readonly navigation: BrowserNavigationReceiptPayload | null;
  readonly input_owner: BrowserInputOwnerPayload;
  readonly tabs: readonly BrowserTabPayload[];
  readonly active_tab_id: string;
  readonly history: readonly BrowserHistoryEntryPayload[];
  readonly history_status: BrowserHistoryStatusPayload | null;
  readonly history_error: string;
  readonly bookmarks: readonly BrowserBookmarkPayload[];
  readonly answers: readonly BrowserAnswerReferencePayload[]; readonly page_permissions?: readonly BrowserPagePermissionPayload[]; readonly popups?: readonly BrowserPopupPayload[]; readonly page_permission_rules?: readonly BrowserPageRulePayload[]; readonly downloads?: readonly BrowserDownloadPayload[]; readonly find?: BrowserFindPayload | null; readonly keyboard_shortcut?: import('../bridge/schemas.browser').BrowserKeyboardShortcutPayload | null; readonly source_progress?: import('../bridge/schemas.browser').BrowserSourceProgressPayload | null;
}
export interface BrowserControlApi {
  readonly state: BrowserViewState;
  readonly error: string;
  readonly control: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => Promise<BrowserControlReplyPayload>;
}
const unavailableInputOwner: BrowserInputOwnerPayload = {
  revision: 0, state: 'unavailable', auto_acquire: false, owner: null, previous_owner: null,
  resumable: false, expires_at: null, cause: 'Browser ownership has not been observed.', receipt_id: '', effect_unobserved: false,
};
const initialState: BrowserViewState = {
  attached: false, target_id: null, generation: null, loading: false,
  can_go_back: false, can_go_forward: false, observation: null, navigation: null,
  input_owner: unavailableInputOwner,
  tabs: [], active_tab_id: '', history: [], history_status: null, history_error: '', bookmarks: [], page_permissions: [], popups: [], page_permission_rules: [], downloads: [], find: null, answers: [], keyboard_shortcut: null, source_progress: null,
};
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}
function integer(value: unknown): value is number { return typeof value === 'number' && Number.isInteger(value) && value >= 0; }
function signedInteger(value: unknown): value is number { return typeof value === 'number' && Number.isInteger(value); }
function readActor(value: unknown): BrowserActor | null {
  if (!isRecord(value) || typeof value.operation_id !== 'string' || typeof value.conversation_id !== 'string'
    || typeof value.standing_agent_id !== 'string' || typeof value.host_id !== 'string'
    || typeof value.endpoint_id !== 'string' || typeof value.attachment_id !== 'string'
    || !integer(value.attachment_revision) || typeof value.accepted_at !== 'string') return null;
  return {
    operation_id: value.operation_id, conversation_id: value.conversation_id, standing_agent_id: value.standing_agent_id,
    host_id: value.host_id, endpoint_id: value.endpoint_id,
    attachment_id: value.attachment_id,
    attachment_revision: value.attachment_revision, accepted_at: value.accepted_at,
  };
}
function readInputOwner(value: unknown): BrowserInputOwnerPayload | null {
  if (!isRecord(value) || !integer(value.revision) || !['human', 'agent', 'transition', 'unavailable'].includes(value.state as string)
    || typeof value.auto_acquire !== 'boolean' || typeof value.resumable !== 'boolean' || typeof value.cause !== 'string'
    || typeof value.receipt_id !== 'string' || typeof value.effect_unobserved !== 'boolean'
    || (value.expires_at !== null && typeof value.expires_at !== 'string')) return null;
  const owner = value.owner === null ? null : readActor(value.owner);
  const previous_owner = value.previous_owner === null ? null : readActor(value.previous_owner);
  if (value.owner !== null && owner === null || value.previous_owner !== null && previous_owner === null) return null;
  return {
    revision: value.revision, state: value.state as BrowserInputOwnerPayload['state'], auto_acquire: value.auto_acquire,
    owner, previous_owner, resumable: value.resumable, expires_at: value.expires_at as string | null,
    cause: value.cause, receipt_id: value.receipt_id, changed_at: typeof value.changed_at === 'string' ? value.changed_at : undefined, effect_unobserved: value.effect_unobserved,
  };
}
function readObservation(value: unknown): BrowserObservationPayload | null {
  if (!isRecord(value) || !integer(value.revision) || !integer(value.document_revision)
    || !integer(value.native_browser_id) || !signedInteger(value.request_status)
    || (value.http_status !== undefined && (!signedInteger(value.http_status) || value.http_status < 0))
    || typeof value.loading !== 'boolean' || typeof value.observed_at !== 'string') return null;
  return {
    revision: value.revision, document_revision: value.document_revision, native_browser_id: value.native_browser_id,
    native_frame_id: typeof value.native_frame_id === 'string' ? value.native_frame_id : undefined,
    native_request_id: typeof value.native_request_id === 'string' ? value.native_request_id : undefined,
    native_event: typeof value.native_event === 'string' ? value.native_event : undefined,
    request_status: value.request_status,
    http_status: typeof value.http_status === 'number' && value.http_status > 0 ? value.http_status : undefined,
    url: typeof value.url === 'string' ? value.url : undefined, title: typeof value.title === 'string' ? value.title : undefined,
    loading: value.loading, observed_at: value.observed_at,
  };
}
function readNavigation(value: unknown): BrowserNavigationReceiptPayload | null {
  if (!isRecord(value) || typeof value.operation_id !== 'string' || typeof value.action !== 'string'
    || !['issued', 'effect_interrupted', 'rejected'].includes(value.outcome as string)
    || typeof value.effect_started !== 'boolean' || value.completion !== 'not_confirmed'
    || value.association !== 'not_correlated') return null;
  const observed_state = readObservation(value.observed_state);
  if (observed_state === null) return null;
  return { operation_id: value.operation_id, action: value.action,
    outcome: value.outcome as BrowserNavigationReceiptPayload['outcome'],
    error_code: typeof value.error_code === 'string' ? value.error_code : undefined,
    effect_started: value.effect_started, completion: 'not_confirmed', association: 'not_correlated', observed_state };
}
function readTabList(value: unknown): BrowserTabPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((tab) => typeof tab.id === 'string' && typeof tab.url === 'string' && typeof tab.title === 'string' && typeof tab.loading === 'boolean' && typeof tab.pinned === 'boolean').map((tab) => ({ id: tab.id as string, url: tab.url as string, title: tab.title as string, loading: tab.loading as boolean, pinned: tab.pinned as boolean }));
}
function readBookmarks(value: unknown): BrowserBookmarkPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((entry) => typeof entry.id === 'string' && typeof entry.url === 'string' && typeof entry.title === 'string' && typeof entry.created_at === 'string').map((entry) => ({ id: entry.id as string, url: entry.url as string, title: entry.title as string, created_at: entry.created_at as string }));
}
function readAnswers(value: unknown): BrowserAnswerReferencePayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((entry) => ['id', 'tab_id', 'conversation_id', 'request_id', 'operation_id', 'observed_url', 'state', 'created_at', 'updated_at'].every((key) => typeof entry[key] === 'string')).map((entry) => ({ id: entry.id as string, tab_id: entry.tab_id as string, conversation_id: entry.conversation_id as string, request_id: entry.request_id as string, operation_id: entry.operation_id as string, observed_url: entry.observed_url as string, state: entry.state as string, created_at: entry.created_at as string, updated_at: entry.updated_at as string }));
}
function readState(value: unknown): BrowserViewState | null {
  if (!isRecord(value) || typeof value.attached !== 'boolean') return null;
  const observation = readObservation(value.observation);
  const navigation = readNavigation(value.navigation);
  const url = typeof value.url === 'string' ? value.url : observation?.url;
  const title = typeof value.title === 'string' ? value.title : observation?.title;
  return {
    attached: value.attached,
    target_id: typeof value.target_id === 'string' ? value.target_id : null,
    generation: integer(value.generation) ? value.generation : null,
    url, title,
    reason: typeof value.reason === 'string' ? value.reason : undefined,
    loading: typeof value.loading === 'boolean' ? value.loading : observation?.loading === true,
    can_go_back: value.can_go_back === true,
    can_go_forward: value.can_go_forward === true,
    error: typeof value.error === 'string' ? value.error : undefined,
    observation, navigation,
    input_owner: readInputOwner(value.input_owner) ?? unavailableInputOwner,
    tabs: readTabList(value.tabs), active_tab_id: typeof value.active_tab_id === 'string' ? value.active_tab_id : '',
    history: readHistory(value.history), history_status: readHistoryStatus(value.history_status), history_error: '', bookmarks: readBookmarks(value.bookmarks), answers: readAnswers(value.answers), page_permissions: readPagePermissions(value.page_permissions), popups: readPopups(value.popups), page_permission_rules: readPageRules(value.page_permission_rules), downloads: readDownloads(value.downloads), find: readFind(value.find), keyboard_shortcut: readBrowserKeyboard(value.keyboard_shortcut), source_progress: readBrowserSourceProgress(value.source_progress),
  };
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
  const pending = useRef(new Map<string, { resolve: (value: BrowserControlReplyPayload) => void; reject: (error: Error) => void; timer: ReturnType<typeof setTimeout> }>());
  const [state, setState] = useState<BrowserViewState>(initialState);
  const [error, setError] = useState('');
  const applyState = useCallback((value: unknown): void => {
    const next = readState(value);
    if (next !== null) {
      if (next.keyboard_shortcut) recordDiagnosticMetadata('browser.keyboard.receipt', { receipt_id: next.keyboard_shortcut.receipt_id, key: next.keyboard_shortcut.key, action: next.keyboard_shortcut.action, target_id: next.keyboard_shortcut.target_id, generation: next.keyboard_shortcut.generation, outcome: next.keyboard_shortcut.outcome, error_code: next.keyboard_shortcut.error_code ?? null });
      setState((previous) => acceptState(previous, next));
    }
  }, []);
  useEffect(() => transport.subscribe((env: FlatEnvelope) => {
    if (env.schema_version === Schema.BrowserState) {
      applyState(env.payload);
      return;
    }
    if (env.schema_version === Schema.BrowserControl) {
      const waiting = env.kind === 'reply' ? pending.current.get(env.correlation_id) : undefined;
      recordDiagnosticMetadata('browser.control.reply', {
        kind: env.kind, correlation_id: env.correlation_id, matched: waiting !== undefined,
        action: isRecord(env.payload) && typeof env.payload.action === 'string' ? env.payload.action : null,
        outcome: isRecord(env.payload) && typeof env.payload.outcome === 'string' ? env.payload.outcome : null,
        observation_revision: isRecord(env.payload) && isRecord(env.payload.observation) && integer(env.payload.observation.revision) ? env.payload.observation.revision : null,
        document_revision: isRecord(env.payload) && isRecord(env.payload.observation) && integer(env.payload.observation.document_revision) ? env.payload.observation.document_revision : null,
      });
      if (env.kind !== 'reply') return;
      if (waiting === undefined || !isRecord(env.payload)) return;
      pending.current.delete(env.correlation_id);
      clearTimeout(waiting.timer);
      const owner = readInputOwner(env.payload.input_owner);
      if (owner !== null) {
        const replyTarget = typeof env.payload.target_id === 'string' ? env.payload.target_id : null;
        const replyGeneration = integer(env.payload.generation) ? env.payload.generation : null;
        setState((previous) => owner.revision >= previous.input_owner.revision
          && replyTarget === previous.target_id && replyGeneration === previous.generation
          ? { ...previous, input_owner: owner } : previous);
      }
      const replyTarget = typeof env.payload.target_id === 'string' ? env.payload.target_id : null;
      const replyGeneration = integer(env.payload.generation) ? env.payload.generation : null;
      const historyStatus = readHistoryStatus(env.payload.history_status), isHistoryRetry = env.payload.action === 'retry_history';
      if (replyTarget !== null && (historyStatus !== null || env.payload.action === 'retry_history')) {
        const history = readHistory(env.payload.history);
        const retryFailed = env.payload.outcome === 'rejected' || Boolean(env.payload.error); const retryError = retryFailed && !(env.payload.error_code === 'history_retry_failed' && (historyStatus?.read_error || historyStatus?.write_error)) ? historyRetryError(typeof env.payload.error_code === 'string' ? env.payload.error_code : undefined, typeof env.payload.error === 'string' ? env.payload.error : undefined) : '';
        setState((previous) => {
          if (replyTarget !== previous.target_id || replyGeneration !== previous.generation || historyStatus !== null && !historyStatusIsFresh(previous.history_status, historyStatus)) return previous;
          return { ...previous, ...(historyStatus === null ? {} : { history_status: historyStatus, history }), ...(isHistoryRetry ? { history_error: retryError } : {}) };
        });
      }
      if (env.payload.action === 'state') {
        applyState(env.payload);
      }
      waiting.resolve(env.payload as unknown as BrowserControlReplyPayload);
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
      payload: { action: 'state', target_id: '', generation: 0, expected_owner_revision: 0, expected_owner_operation_id: '' },
    });
    if (!sent.ok) {
      pending.current.delete(correlation_id);
      clearTimeout(timer);
    }
  }, [transport]);
  const control = useCallback(async (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): Promise<BrowserControlReplyPayload> => {
    const answerAction = action === 'record_answer_ref' || action === 'close_answer_ref' || action === 'save_answer_palace' || action === 'answer_palace_state'
      || action === 'prepare_answer_prime' || action === 'answer_prime_state';
    const currentOwnerAction = action === 'take_wheel' || action === 'stop_agent';
    const target_id = currentOwnerAction ? '' : state.target_id ?? ''; const generation = currentOwnerAction ? 0 : state.generation ?? 0;
    if (!currentOwnerAction && (target_id === '' || state.generation === null)) throw new Error('Browser target is not attached');
    const correlation_id = uuid();
    const expected_document_revision = ['navigate', 'home', 'back', 'forward', 'reload', 'stop', 'toggle_bookmark'].includes(action) ? state.observation?.document_revision : undefined;
    const expected_owner_operation_id = currentOwnerAction ? '' : options?.expected_owner_operation_id ?? (action === 'resume_agent' ? state.input_owner.previous_owner?.operation_id ?? '' : state.input_owner.owner?.operation_id ?? '');
    const payload = { action, target_id, generation,
      expected_owner_revision: currentOwnerAction ? 0 : state.input_owner.revision, expected_owner_operation_id,
      ...(expected_document_revision === undefined ? {} : { expected_document_revision }),
    ...(action === 'navigate' || action === 'new_tab' ? { url: url ?? '' } : {}),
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
      expected_document_revision: expected_document_revision ?? null,
      expected_owner_revision: currentOwnerAction ? 0 : state.input_owner.revision,
      expected_owner_operation_id,
    });
    const reply = new Promise<BrowserControlReplyPayload>((resolve, reject) => {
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
