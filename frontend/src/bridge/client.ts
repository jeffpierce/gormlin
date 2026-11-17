import { bindRequestBookmarks } from './requestBookmarks';
import { createPendingRequests } from './pendingRequests';
import type { RequestObservation } from './clientTypes';
export type { RequestObservation } from './clientTypes';
import { withOperationCleanup } from './operationCleanup';
import { OnboardingAPIKeySchema, ProviderRouteEnrollmentSchema } from './generated/providers.gen';
import { createTransport, type FlatEnvelope, type Transport } from './transport';
import { readReady } from './clientReady';
import { createReadySubscriptions, freezeReadyIdentity } from './clientReadySubscription';
import type { HostReadyIdentity } from './clientReadySubscription';
import { createReadAdmission, isPollingRead } from './readAdmission';
import { createReadAdmissionDiagnostics } from './readAdmissionDiagnostics';
import { createUnparsedReporter } from './unparsedReport';
import { uiEventRequests } from './uiEventClient';
import { asRefusalCause } from './refusalCause';
import { composeClientRequests, recoveryRequests, type ClientRequest } from './clientRequests';
import type { SchemaEvent } from './claudeCodeSetupClient';
import type { HostDiagnosticsRequest, HostDiagnosticsReply } from './generated/hostDiagnostics.gen';
import type { UIEventInput, UIEventReply } from './uiEventClient';
import type { ConversationScope } from './conversationInboxClient';
import type { BindingIntent } from './generated/expectedBinding.gen';
import type { BrowserAnswerForward } from './generated/browserAnswerPrime.gen';
import { Schema, isListedInboundSchema, parseInbound, type InboundEnvelope } from './schemas';
import { createOperationTracker, type InboundEnvelope as TrackerEnvelope, type OperationHandle, type OperationTracker } from './sequence';
import { failure, isObject, mintId, noHost, numberValue, stringValue, type Accepted, type BridgeErrorReply, type BridgeFailure, type CancelReply, type HostClientOptions, type HostReady, type JsonObject, type SendInput, type TranscriptReply } from './clientTypes';
export type { FlatEnvelope, Transport, OperationHandle, OperationTracker, SchemaEvent, Accepted, BridgeErrorReply, BridgeFailure, CancelReply, HostClientOptions, HostReady, SendInput, TranscriptReply };
export type HostClient = ReturnType<typeof composeClientRequests> & {
  ready(): Promise<HostReady>;
  subscribeRequestObservations(fn: (observation: RequestObservation) => void): () => void;
  unresolvedRequests(): readonly RequestObservation[];
  requestBookmarks: import('./requestBookmarks').BookmarkStore;
  lastReady(): HostReady | null;
  subscribeHostReady(listener: (ready: HostReadyIdentity) => void): () => void;
  hostState(): 'host' | 'no-host';
  send(input: SendInput): Promise<{ accepted: Accepted; handle: OperationHandle }>;
  cancel(operation_id: string, scope?: ConversationScope): Promise<CancelReply>;
  hostDiagnostics(options?: HostDiagnosticsRequest): Promise<HostDiagnosticsReply>;
  uiEvent(input: UIEventInput): Promise<UIEventReply>;
  loadTranscript(conversation_id: string | null): Promise<TranscriptReply>;
  sendRaw(env: FlatEnvelope): Promise<void>;
  /** The page's one request path: every request declares the reply schemas it will accept. */
  request: ClientRequest;
  subscribeErrors(fn: (reply: BridgeErrorReply) => void): () => void;
  subscribeEvents(fn: (event: SchemaEvent) => void): () => void;
};
export function createHostClient(options: HostClientOptions = {}): HostClient {
  const timeoutMs = options.timeoutMs ?? 10_000;
  const transport = options.transport ?? createTransport();
  const tracker = options.tracker ?? createOperationTracker();
  const readySubscriptions = createReadySubscriptions();
  let readyState: HostReady | null = null;
  let coordinates: Pick<HostReady, 'standing_agent_id' | 'conversation_id' | 'conversation_head_id' | 'conversation_generation'> | null = null;
  let readyPromise: Promise<HostReady> | null = null;
  let resolveReady: ((value: HostReady) => void) | null = null;
  const pending = createPendingRequests(transport); const directReads = new Set<string>();
  const requestBookmarks = bindRequestBookmarks(transport, pending);
  let rejectReady: ((reason: BridgeFailure) => void) | null = null;
  let readyTimer: ReturnType<typeof setTimeout> | undefined;
  let epoch = transport.connection?.().epoch ?? 0;
  const errorListeners = new Set<(reply: BridgeErrorReply) => void>();
  /** Host progress fan-out for request families; message events use their typed tracker. */
  const eventListeners = new Set<(event: SchemaEvent) => void>();
  const operations = new Map<string, { message_id: string; message_generation: number; scope?: ConversationScope; legacy: boolean }>();
  const observeCoordinates = (next: NonNullable<typeof coordinates>): void => {
    if (coordinates?.conversation_id === next.conversation_id
      && (next.conversation_generation < coordinates.conversation_generation
        || (next.conversation_generation === coordinates.conversation_generation
          && next.conversation_head_id !== coordinates.conversation_head_id))) return;
    coordinates = next;
  };
  const hostState = (): 'host' | 'no-host' => (transport.state().state === 'no-host' ? 'no-host' : 'host');
  const observeAdmission = createReadAdmissionDiagnostics((event) => {
    void uiEventRequests(request).uiEvent(event).catch(() => undefined);
  }, hostState);
  const readAdmission = createReadAdmission({ failure, onEvent: (event) => observeAdmission('background', event) });
  // UI refreshes can launch several distinct queries in one render. Bound the
  // foreground reads too; otherwise they bypass readAdmission and flood the
  // host's four-slot diagnostic lane before its first read can complete.
  const directAdmission = createReadAdmission({ maxInflight: 2, maxWaiting: 32, failure,
    onEvent: (event) => observeAdmission('foreground', event) });
  const requestNow = (kind: string, schema_version: string, payload: JsonObject, schemas: readonly string[], deadlineMs: number, correlation_id: string): Promise<unknown> => {
    requestedSchemas.add(schema_version);
    const indefinite = kind === 'command' && (schema_version === OnboardingAPIKeySchema && payload.action === 'connect' || schema_version === ProviderRouteEnrollmentSchema) && deadlineMs === 0;
    try { requestBookmarks.reserve({ kind, schema_version, correlation_id, payload }, stringValue((readyState as unknown as JsonObject | null)?.host_incarnation)); }
    catch (cause) { return Promise.reject({ ...failure('bookmark-refused', schema_version, correlation_id, 'The request was not submitted because recovery identity could not be reserved.', cause), delivery: 'unsent' }); }
    return pending.request({ kind, schema_version, correlation_id, payload }, schemas, indefinite ? undefined : deadlineMs,
      stringValue((readyState as unknown as JsonObject | null)?.host_incarnation));
  };
  const request: ClientRequest = (kind, schema_version, payload, schemas, deadlineMs = timeoutMs, observeCorrelation): Promise<unknown> => { let correlation_id: string;
    try { correlation_id = mintId(); observeCorrelation?.(correlation_id); } catch (cause: unknown) { return Promise.reject(cause); } const polling = isPollingRead(kind, schema_version, payload);
    if (polling) return readAdmission.submit({ schema: schema_version, correlation_id, deadline: Date.now() + deadlineMs,
      canDispatch: () => hostState() === 'no-host' ? 'unavailable' : directReads.size > 0 ? 'waiting' : 'ready', dispatch: (remaining) => requestNow(kind, schema_version, payload, schemas, remaining, correlation_id) });
    if (kind !== 'query') return requestNow(kind, schema_version, payload, schemas, deadlineMs, correlation_id);
    directReads.add(correlation_id);
    return directAdmission.submit({ schema: schema_version, correlation_id, deadline: Date.now() + deadlineMs,
      canDispatch: () => hostState() === 'no-host' ? 'unavailable' : 'ready',
      dispatch: (remaining) => requestNow(kind, schema_version, payload, schemas, remaining, correlation_id),
    }).finally(() => { directReads.delete(correlation_id); readAdmission.wake(); });
  };
  const ingestEvent = (inbound: InboundEnvelope): void => {
    const payload = isObject(inbound.payload) ? (inbound.payload as JsonObject) : undefined;
    if (!payload) return;
    let env: TrackerEnvelope | undefined;
    const operation_id = stringValue(payload.operation_id);
    switch (inbound.schema_version) {
      case Schema.MessageAccepted: {
        const command_id = stringValue(payload.command_id);
        if (operation_id && command_id) env = { ...payload, type: 'accepted', operation_id, command_id };
        break;
      }
      case Schema.MessageStream: {
        const sequence = numberValue(payload.sequence);
        if (operation_id && sequence !== undefined) env = { ...payload, type: 'stream', operation_id, sequence };
        break;
      }
      case Schema.MessageResult:
        if (payload.outcome === 'completed' && operations.get(operation_id ?? '')?.legacy && coordinates
          && payload.conversation_id === coordinates.conversation_id
          && payload.standing_agent_id === coordinates.standing_agent_id) {
          const head = stringValue(payload.conversation_head_id);
          const generation = numberValue(payload.conversation_generation);
          if (head && generation !== undefined && generation >= 0) {
            observeCoordinates({ ...coordinates, conversation_head_id: head, conversation_generation: generation });
            console.info('bridge.conversation.committed', { operation_id, conversation_id: coordinates.conversation_id, head_id: head, generation });
          }
        }
        if (operation_id) env = { ...payload, type: 'result', operation_id };
        break;
      case Schema.MessageError:
        env = { ...payload, type: 'error' };
        break;
      default:
        return;
    }
    if (env) tracker.ingest(env);
  };
  // Structured, payload-free, once per distinct (schema_version, reason) per minute with a count; not a console line per message.
  const reportUnparsed = createUnparsedReporter((event) => { void uiEventRequests(request).uiEvent(event).catch(() => undefined); });
  // Schemas this client has sent a request for: a reply for one of them with nothing pending is a late reply, not an unknown message.
  const requestedSchemas = new Set<string>();
  const handleInbound = (flat: FlatEnvelope): void => {
    const expected = typeof flat.correlation_id === 'string' ? pending.get(flat.correlation_id)?.schemas : undefined;
    const inbound = parseInbound(flat, expected);
    if ('ok' in inbound) {
      const waiting = typeof flat.correlation_id === 'string' && pending.has(flat.correlation_id);
      reportUnparsed({ reason: inbound.reason, schema_version: flat.schema_version, kind: flat.kind, pending: waiting,
        known: isListedInboundSchema(flat.schema_version) || (typeof flat.schema_version === 'string' && requestedSchemas.has(flat.schema_version)) });
      const current = flat.kind === 'reply' && typeof flat.correlation_id === 'string'
        ? pending.get(flat.correlation_id) : undefined;
      if (current) {
        pending.settle(flat.correlation_id, { error: failure(inbound.reason === 'unknown-schema-version' ? 'unexpected-reply' : 'malformed-reply',
          flat.schema_version, flat.correlation_id,
          inbound.reason === 'unknown-schema-version' ? 'The correlated host reply schema was not expected.'
            : `The correlated host reply was malformed (${inbound.reason}).`) });
      }
      return;
    }
    if (inbound.schema_version === Schema.HostReady) {
      const parsedReady = readReady(inbound.payload);
      if (!parsedReady) { console.warn('bridge.client.malformed_ready'); return; }
      const ready = freezeReadyIdentity(parsedReady);
      readyState = ready; observeCoordinates(ready);
      const resolve = resolveReady;
      clearTimeout(readyTimer); readyTimer = undefined; rejectReady = null;
      resolveReady = null; readyPromise = null;
      readySubscriptions.publish(ready);
      resolve?.(readyState ?? ready);
      return;
    }
    if (inbound.schema_version === Schema.MessageAccepted) { requestBookmarks.accepted(inbound.correlation_id as string, inbound.payload); pending.accepted(inbound.correlation_id as string, inbound.payload); }
    if (inbound.kind === 'event') {
      ingestEvent(inbound);
      const payload = isObject(inbound.payload) ? (inbound.payload as JsonObject) : {};
      eventListeners.forEach((listener) => { try { listener({ schema_version: inbound.schema_version,
        correlation_id: inbound.correlation_id as string, payload }); } catch { console.warn('bridge.client.event_listener_failed'); } });
    }
    const correlation_id = inbound.correlation_id as string;
    if (inbound.schema_version === Schema.BridgeError) {
      const payload = isObject(inbound.payload) ? (inbound.payload as JsonObject) : {};
      errorListeners.forEach((listener) => { try { listener({ schema_version: inbound.schema_version, correlation_id, payload }); } catch { console.warn('bridge.client.error_listener_failed'); } });
    }
    const current = pending.get(correlation_id);
    if (!current) return;
    if (inbound.kind !== 'reply' && inbound.schema_version !== Schema.MessageAccepted) return;
    if (inbound.schema_version === Schema.BridgeError) {
      const payload = isObject(inbound.payload) ? (inbound.payload as JsonObject) : {};
      const code = stringValue(payload.code);
      // The host's closed cause_type travels with the rejection so a surface can
      // render one glyph+word for the refusal without parsing the message.
      const cause_type = asRefusalCause(payload.cause_type);
      pending.settle(correlation_id, { error: code
        ? { ...failure(code, inbound.schema_version, correlation_id, stringValue(payload.message) ?? code),
          ...(cause_type === undefined ? {} : { cause_type }) }
        : failure('malformed-reply', inbound.schema_version, correlation_id, 'The bridge error reply has no typed code.') });
    } else if (current.schemas.includes(inbound.schema_version)) {
      pending.settle(correlation_id, { value: inbound.payload });
    } else {
      pending.settle(correlation_id, { error: failure('unexpected-reply', inbound.schema_version, correlation_id, 'The correlated reply schema was not expected.') });
    }
  };
  transport.subscribeConnection?.((status) => {
    if (status.epoch === epoch && status.phase !== 'closed') return;
    epoch = status.epoch; readyState = null; coordinates = null;
    const cause = status.cause ?? 'The host connection was replaced.';
    pending.disconnect(cause);
    clearTimeout(readyTimer); readyTimer = undefined;
    rejectReady?.(failure('disconnected', Schema.HostReady, null, cause));
    resolveReady = null; rejectReady = null; readyPromise = null;
    directAdmission.wake(); readAdmission.wake();
  });
  transport.subscribe((env) => handleInbound(env));
  const ready = (): Promise<HostReady> => {
    if (readyState) return Promise.resolve(readyState);
    if (hostState() === 'no-host') return Promise.reject(noHost(Schema.HostReady));
    if (readyPromise) return readyPromise;
    readyPromise = new Promise<HostReady>((resolve, reject) => {
      resolveReady = resolve; rejectReady = reject;
      readyTimer = setTimeout(() => {
        if (!resolveReady) return;
        resolveReady = null; rejectReady = null; readyPromise = null; readyTimer = undefined;
        reject(failure('reply-timeout', Schema.HostReady, null, 'The host ready event did not arrive before the deadline.'));
      }, timeoutMs);
    });
    return readyPromise;
  };
  const send = (input: SendInput): Promise<{ accepted: Accepted; handle: OperationHandle }> => {
    if (hostState() === 'no-host') return Promise.reject(noHost(Schema.MessageSend));
    const scope = input.scope;
    const target = scope ?? coordinates;
    if (!readyState || !target) return Promise.reject(failure('not-ready', Schema.MessageSend, null, 'The host has not published a ready conversation state.'));
    const targetHead = scope === undefined ? coordinates!.conversation_head_id : scope.head_id;
    const targetGeneration = scope === undefined ? coordinates!.conversation_generation : scope.generation;
    let command_id: string; let message_id: string; let operation_id: string; let trace_id: string; let causal_id: string;
    try {
      command_id = mintId(); message_id = mintId(); operation_id = mintId(); trace_id = mintId(); causal_id = mintId();
    } catch (cause: unknown) { return Promise.reject(cause); }
    const message_generation = input.message_generation ?? 1;
    operations.set(operation_id, { message_id, message_generation, scope, legacy: scope === undefined });
    const payload: JsonObject = {
      schema_version: Schema.MessageSend, command_id, operation_id, trace_id,
      causal: { causal_id, parent_operation_id: null, command_id, conversation_id: target.conversation_id, conversation_head_id: targetHead, message_id, message_generation, stream_id: null, sequence: null, emitted_by: 'frontend', reason: 'page-send' },
      created_at: new Date().toISOString(), config_revision: input.config_revision ?? input.route_model?.configuration_revision ?? null, actor: 'operator', redaction: { secrets_excluded: true, bodies_excluded: true },
      standing_agent_id: target.standing_agent_id, conversation_id: target.conversation_id, conversation_head_id: targetHead, expected_conversation_generation: targetGeneration,
      ...(scope === undefined ? {} : { attachment_id: scope.attachment_id, attachment_revision: scope.attachment_revision }),
      ...(input.model_choice_revision === undefined ? {} : { model_choice_revision: input.model_choice_revision }),
      message_id, message_generation, ...('route_model' in input ? { route_model: input.route_model }
        : { model_binding_id: input.model_binding_id, expected_binding: input.expected_binding }),
      execution_mode: input.execution_mode, input: input.input, stream: input.stream, client_capabilities: input.client_capabilities ?? {}, ...(input.browser_answer_forward === undefined ? {} : { browser_answer_forward: input.browser_answer_forward }),
    };
    return request('command', Schema.MessageSend, payload, [Schema.MessageAccepted]).then((value) => {
      if (!isObject(value) || !stringValue(value.operation_id) || !stringValue(value.command_id) || !stringValue(value.message_id)) throw failure('malformed-reply', Schema.MessageAccepted, null, 'The accepted reply is missing operation identity.');
      const accepted = value as Accepted;
      const meta = operations.get(operation_id);
      operations.delete(operation_id);
      operations.set(accepted.operation_id, { message_id, message_generation, scope: meta?.scope, legacy: meta?.legacy ?? scope === undefined });
      return { accepted, handle: withOperationCleanup(tracker.handle(accepted.operation_id), () => operations.delete(accepted.operation_id)) };
    }).catch((cause: unknown) => { operations.delete(operation_id); throw cause; });
  };
  const cancel = (operation_id: string, scope?: ConversationScope): Promise<CancelReply> =>
    request('command', Schema.MessageCancel, { schema_version: Schema.MessageCancel, target_operation_id: operation_id, ...(scope === undefined ? {} : { attachment_id: scope.attachment_id, attachment_revision: scope.attachment_revision, conversation_id: scope.conversation_id }) }, [Schema.MessageCancel]) as Promise<CancelReply>;
  const loadTranscript = (conversation_id: string | null): Promise<TranscriptReply> =>
    (request('query', Schema.TranscriptLoad, { conversation_id }, [Schema.TranscriptLoad]) as Promise<TranscriptReply>).then((reply) => {
      observeCoordinates({ standing_agent_id: reply.standing_agent_id, conversation_id: reply.conversation_id, conversation_head_id: reply.head_id, conversation_generation: reply.generation });
      return reply;
    });
  const sendRaw = (env: FlatEnvelope): Promise<void> => {
    if (hostState() === 'no-host') return Promise.reject(noHost(env.schema_version, env.correlation_id));
    const sent = transport.send(env);
    if (!sent.ok) return Promise.reject(noHost(env.schema_version, env.correlation_id));
    return Promise.resolve();
  };
  const subscribeErrors = (fn: (reply: BridgeErrorReply) => void): (() => void) => { errorListeners.add(fn); return () => errorListeners.delete(fn); };
  const subscribeEvents = (fn: (event: SchemaEvent) => void): (() => void) => { eventListeners.add(fn); return () => eventListeners.delete(fn); };
  const lastReady = (): HostReady | null => readyState && coordinates ? {
    ...readyState, ...coordinates,
    standing: { ...readyState.standing, standing_agent_id: coordinates.standing_agent_id,
      conversation_id: coordinates.conversation_id, head_id: coordinates.conversation_head_id,
      generation: coordinates.conversation_generation } as HostReady['standing'],
  } : readyState;
  const recovery = recoveryRequests(request, (reply) => {
    if (coordinates?.conversation_id === reply.conversation_id && reply.generation >= 0) {
      observeCoordinates({ ...coordinates, conversation_head_id: reply.head_id, conversation_generation: reply.generation });
    }
  });
  return { subscribeRequestObservations: pending.subscribeRequestObservations, unresolvedRequests: requestBookmarks.snapshot, requestBookmarks, ...composeClientRequests(request, subscribeEvents, recovery), ready, lastReady, subscribeHostReady: readySubscriptions.subscribe, hostState, send, cancel, loadTranscript, sendRaw, request, subscribeErrors, subscribeEvents };
}

// One client per page. Every host message reaches every client on the shared transport, and a client
// that did not send a request sees its reply as an orphan; a second client turned each reply into noise.
let pageClient: HostClient | null = null;
export function pageHostClient(): HostClient {
  pageClient ??= createHostClient();
  return pageClient;
}
