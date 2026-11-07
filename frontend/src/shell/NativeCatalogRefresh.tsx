import { CodedMessage } from './CodedMessage';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { NativeCatalogCommand, NativeCatalogOffer, NativeCatalogQuery } from '../bridge/nativeCatalogClient';
import type { ComposerBinding, ComposerOperation } from './composerTypes';
import type { RouteModelChoice } from './routeModelChoice';
import { stateFor } from '../state-vocab';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import './NativeCatalogRefresh.css';

export interface NativeCatalogRefreshProps {
  readonly client: HostClient;
  readonly ready: HostReady | null;
  readonly selectedBinding?: ComposerBinding;
  readonly selectedRouteModel?: RouteModelChoice | null;
  readonly operations: readonly ComposerOperation[];
}

type BusyAction = 'inspect' | 'prepare' | 'cancel';
type RetainedCommand = { readonly contextKey: string; readonly command: NativeCatalogCommand };

function terminalKey(operations: readonly ComposerOperation[]): string {
  return operations.filter((operation) => ['completed', 'failed', 'cancelled', 'held', 'interrupted'].includes(operation.state))
    .map((operation) => `${operation.requestId}:${operation.operationId ?? ''}:${operation.state}`).sort().join('|');
}
function shortId(value: string | undefined): string { return value === undefined ? 'unavailable' : value.length > 16 ? `${value.slice(0, 8)}…${value.slice(-4)}` : value; }
function safeError(error: unknown): string {
  if (error instanceof Error && error.message !== '') return error.message;
  if (typeof error === 'object' && error !== null && !Array.isArray(error)) {
    const value = error as Record<string, unknown>;
    if (typeof value.code === 'string' && typeof value.message === 'string') return `${value.code}: ${value.message}`;
    if (typeof value.message === 'string' && value.message !== '') return value.message;
  }
  return 'Native tool catalog action could not be completed.';
}
function errorCode(error: unknown): string | undefined {
  if (typeof error === 'object' && error !== null && !Array.isArray(error) && typeof (error as Record<string, unknown>).code === 'string') return (error as Record<string, string>).code;
  return undefined;
}
function isUnanswered(error: unknown): boolean {
  const code = errorCode(error);
  return code === undefined || !code.startsWith('ERR-');
}

export function NativeCatalogRefresh({ client, ready, selectedBinding, selectedRouteModel, operations }: NativeCatalogRefreshProps) {
  const conversationId = ready?.conversation_id ?? '';
  const headId = ready?.conversation_head_id ?? '';
  const generation = ready?.conversation_generation ?? -1;
  const attachmentId = ready?.attachment?.attachment_id ?? '';
  const attachmentRevision = ready?.attachment?.attachment_revision ?? -1;
  // A pool reference (a saved pool or Auto) names no native model until the host picks one for a message.
  const routeChoice = selectedRouteModel?.execution_mode === 'native_agent' && !selectedRouteModel.pool_id ? selectedRouteModel : undefined;
  const bindingId = selectedRouteModel == null && selectedBinding?.execution_mode === 'native_agent' ? selectedBinding.model_binding_id : '';
  const query = useMemo<NativeCatalogQuery | null>(() => attachmentId === '' || attachmentRevision < 0 || (bindingId === '' && routeChoice === undefined) || conversationId === '' || headId === '' || generation < 0 ? null : {
    attachment_id: attachmentId, attachment_revision: attachmentRevision, conversation_id: conversationId,
    expected_head_id: headId, expected_generation: generation, model_binding_id: bindingId,
    ...(routeChoice === undefined ? {} : { route_model: routeChoice }),
  }, [attachmentId, attachmentRevision, bindingId, conversationId, generation, headId, routeChoice]);
  const terminal = terminalKey(operations);
  const contextKey = query === null ? '' : [query.conversation_id, query.expected_head_id, query.expected_generation,
    query.attachment_id, query.attachment_revision, query.model_binding_id, JSON.stringify(query.route_model ?? null), terminal].join(':');
  const [offer, setOffer] = useState<NativeCatalogOffer | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<BusyAction | null>(null);
  const [retained, setRetained] = useState<RetainedCommand | null>(null);
  const [expanded, setExpanded] = useState(false);
  const actionSequence = useRef(0);
  const mounted = useRef(true);
  const observedContext = useRef('');
  const contextRef = useRef(contextKey);
  contextRef.current = contextKey;
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; actionSequence.current += 1; };
  }, []);
  const owns = useCallback((key: string, token: number) => mounted.current && contextRef.current === key && actionSequence.current === token, []);

  const inspect = useCallback(async (key: string, sourceQuery: NativeCatalogQuery, action: BusyAction = 'inspect') => {
    const token = ++actionSequence.current;
    setBusy(action); setError(null);
    try {
      const next = await client.inspectNativeCatalog(sourceQuery);
      if (owns(key, token)) setOffer(next);
    } catch (cause: unknown) {
      if (owns(key, token)) setError(safeError(cause));
    } finally {
      if (owns(key, token)) setBusy(null);
    }
  }, [client, owns]);

  useEffect(() => {
    if (query === null) { setOffer(null); setError(null); setRetained(null); setBusy(null); return; }
    const contextChanged = observedContext.current !== contextKey;
    observedContext.current = contextKey;
    if (!expanded) { if (contextChanged) setOffer(null); setError(null); setBusy(null); return; }
    setOffer(null);
    void inspect(contextKey, query);
  }, [contextKey, expanded, inspect, query]);
  useEffect(() => {
    if (retained !== null && retained.contextKey !== contextKey) setRetained(null);
  }, [contextKey, retained]);

  const runCommand = useCallback(async (command: NativeCatalogCommand) => {
    if (query === null || contextKey === '') return;
    const key = contextKey; const token = ++actionSequence.current;
    setBusy(command.action); setError(null); setRetained({ contextKey: key, command });
    try {
      await client.refreshNativeCatalog(command);
      if (!owns(key, token)) return;
      setRetained(null);
      try {
        const next = await client.inspectNativeCatalog(query);
        if (owns(key, token)) setOffer(next);
      } catch { if (owns(key, token)) setError('The action was accepted, but current native refresh status could not be read. Check status.'); }
    } catch (cause: unknown) {
      if (owns(key, token)) { if (!isUnanswered(cause)) setRetained(null); setError(safeError(cause)); }
    } finally { if (owns(key, token)) setBusy(null); }
  }, [client, contextKey, owns, query]);

  const currentOffer = observedContext.current === contextKey ? offer : null;
  const prepare = useCallback(() => {
    if (query === null || currentOffer?.available !== true || currentOffer.fingerprint === undefined) return;
    const retry = retained?.contextKey === contextKey && retained.command.action === 'prepare' ? retained.command : undefined;
    void runCommand(retry ?? { ...query, command_id: crypto.randomUUID(), action: 'prepare', expected_fingerprint: currentOffer.fingerprint });
  }, [contextKey, currentOffer, query, retained, runCommand]);
  const cancel = useCallback(() => {
    if (query === null || currentOffer?.refresh?.state !== 'pending') return;
    const retry = retained?.contextKey === contextKey && retained.command.action === 'cancel' ? retained.command : undefined;
    void runCommand(retry ?? { ...query, command_id: crypto.randomUUID(), action: 'cancel', refresh_command_id: currentOffer.refresh.command_id });
  }, [contextKey, currentOffer, query, retained, runCommand]);
  const retry = useCallback(() => {
    if (retained?.contextKey === contextKey && busy === null) void runCommand(retained.command);
  }, [busy, contextKey, retained, runCommand]);
  const checkStatus = useCallback(() => { if (query !== null) void inspect(contextKey, query); }, [contextKey, inspect, query]);

  if (query === null) return null;
  const refresh = currentOffer?.refresh;
  const state = error !== null ? stateFor('failed') : busy !== null ? stateFor('loading')
    : currentOffer === null ? stateFor('no-data')
      : currentOffer.pending_stale === true ? stateFor('stale')
      : refresh?.state === 'pending' ? stateFor('pending') : refresh?.state === 'consumed' ? stateFor('accepted')
        : refresh?.state === 'cancelled' || refresh?.state === 'superseded' ? stateFor('cancelled')
          : currentOffer?.available === true ? stateFor('healthy') : stateFor('unavailable');
  const stateText = error !== null ? 'check failed' : busy !== null ? 'checking' : currentOffer === null ? 'refresh eligibility not checked'
    : currentOffer.pending_stale === true ? 'stale pending refresh' : refresh?.state ?? (currentOffer.available ? 'available' : 'unavailable');
  const actionLocked = busy !== null;
  return <details className="nativeCatalogRefresh" aria-label="Native tool refresh" open={expanded} onToggle={(event) => setExpanded(event.currentTarget.open)}>
    <summary className="nativeCatalogRefresh__summary target-size"><span>Native tool refresh</span>
      {currentOffer === null && error === null && busy === null
        ? <span className="nativeCatalogRefresh__unchecked">Not checked</span>
        : <StatusIndicator state={state} />}</summary>
    <div className="nativeCatalogRefresh__body">
      <p className="nativeCatalogRefresh__explain">This checks whether a native tool refresh can be prepared. It does not list native tools. Refresh prepares the next explicit message to start a new provider context using saved history, and makes no provider request.</p>
      <p className="nativeCatalogRefresh__state"><strong>Current state:</strong> {stateText}. Preparation itself makes no provider request.{refresh?.state === 'consumed' ? ' Consumed means the accepted message owns the provider outcome; it does not claim success.' : ''}</p>
      {(currentOffer?.available !== true || currentOffer?.pending_stale === true) && <p className="nativeCatalogRefresh__reason">{currentOffer?.reason || 'The prepared native refresh is stale; prepare a new refresh for the current conversation state.'}</p>}
      {error !== null && <p className="nativeCatalogRefresh__error" role="alert"><CodedMessage text={error} /></p>}
      <div className="nativeCatalogRefresh__actions">
        <button className="target-size" type="button" onClick={prepare} disabled={actionLocked || currentOffer?.available !== true || currentOffer.fingerprint === undefined}>Refresh native tools</button>
        <button className="target-size" type="button" onClick={cancel} disabled={actionLocked || refresh?.state !== 'pending'}>Cancel prepared refresh</button>
        <button className="target-size" type="button" onClick={checkStatus} disabled={actionLocked}>Check status</button>
        {retained?.contextKey === contextKey && <button className="target-size" type="button" onClick={retry} disabled={actionLocked}>Retry last action</button>}
      </div>
      {(retained !== null || refresh !== undefined || currentOffer !== null) && <details className="nativeCatalogRefresh__details">
        <summary>Details and durable IDs</summary>
        <dl>
          <dt>Conversation</dt><dd>{shortId(query.conversation_id)}</dd>
          <dt>Head</dt><dd>{shortId(query.expected_head_id)} · generation {query.expected_generation}</dd>
          <dt>Attachment</dt><dd>{shortId(query.attachment_id)} · revision {query.attachment_revision}</dd>
          {query.route_model ? <><dt>Route and model</dt><dd>{shortId(query.route_model.route_instance_id)} · {query.route_model.vendor_model_id} · observation {shortId(query.route_model.observation_id)}</dd></>
            : <><dt>Binding</dt><dd>{shortId(query.model_binding_id)}</dd></>}
          {currentOffer?.fingerprint !== undefined && <><dt>Offer fingerprint</dt><dd>{shortId(currentOffer.fingerprint)}</dd></>}
          {refresh !== undefined && <><dt>Refresh command</dt><dd>{shortId(refresh.command_id)} · {refresh.state}</dd><dt>Receipt</dt><dd>{shortId(refresh.receipt_id)}</dd><dt>Source receipt</dt><dd>{shortId(refresh.source_receipt_id)}</dd><dt>Source session</dt><dd>{shortId(refresh.source_session_id)}</dd></>}
          {retained !== null && <><dt>Retained retry</dt><dd>{retained.command.action} · {shortId(retained.command.command_id)}</dd></>}
        </dl>
      </details>}
    </div>
  </details>;
}

export default NativeCatalogRefresh;
