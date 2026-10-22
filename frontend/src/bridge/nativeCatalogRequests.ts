import { Schema } from './schemas';
import type {
  NativeCatalogBinding, NativeCatalogCommand, NativeCatalogMutationReply, NativeCatalogOffer,
  NativeCatalogQuery, NativeCatalogRefreshState, NativeCatalogRouteModel, NativeCatalogSnapshot,
} from './nativeCatalogWire';
import { validRouteModelChoice } from '../shell/routeModelChoice';
import { isEmptyNativeHome, parseNativeHome } from './nativeHomeWire';

type JsonObject = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: JsonObject, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

const object = (value: unknown, label: string): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed native catalog ${label}.`);
  return value as JsonObject;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string' || value.length === 0) throw new Error(`Malformed native catalog ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error(`Malformed native catalog ${label}.`);
  return value;
};
const bool = (value: unknown, label: string): boolean => {
  if (typeof value !== 'boolean') throw new Error(`Malformed native catalog ${label}.`);
  return value;
};

function parseCoordinate(value: unknown, label: string) {
  const x = object(value, label);
  return {
    conversation_id: text(x.conversation_id, `${label}.conversation_id`),
    standing_agent_id: text(x.standing_agent_id, `${label}.standing_agent_id`),
    head_id: text(x.head_id, `${label}.head_id`),
    generation: integer(x.generation, `${label}.generation`),
  };
}
function parseBinding(value: unknown, label: string, routeModel: boolean): NativeCatalogBinding {
  const x = object(value, label);
  const mode = text(x.execution_mode, `${label}.execution_mode`);
  if (mode !== 'ordinary' && mode !== 'native_agent') throw new Error(`Malformed native catalog ${label}.execution_mode.`);
  const bindingId = routeModel && x.model_binding_id === '' ? '' : text(x.model_binding_id, `${label}.model_binding_id`);
  return { model_binding_id: bindingId, account_id: text(x.account_id, `${label}.account_id`), route_instance_id: text(x.route_instance_id, `${label}.route_instance_id`), route_type_id: text(x.route_type_id, `${label}.route_type_id`), route_generation: integer(x.route_generation, `${label}.route_generation`), vendor_model_id: text(x.vendor_model_id, `${label}.vendor_model_id`), execution_mode: mode };
}
function parseRouteModel(value: unknown, label: string): NativeCatalogRouteModel {
  const route = object(value, label);
  // A host coordinate can explicitly lack inventory provenance after credential
  // rotation. Validate the semantic choice separately from that observation.
  if (!validRouteModelChoice({ ...route, ...(route.observation_id === '' ? { observation_id: undefined } : {}) })) throw new Error(`Malformed native catalog ${label}.`);
  const observedAt = text(route.observation_at, `${label}.observation_at`);
  if (!Number.isFinite(Date.parse(observedAt))) throw new Error(`Malformed native catalog ${label}.observation_at.`);
  const provenance = route.observation_provenance;
  // Go always serializes observation_at. A missing inventory is explicitly
  // unavailable with time.Time{}; historical coordinates omit the marker.
  const zeroTime = observedAt === '0001-01-01T00:00:00Z';
  if (provenance === 'unavailable' ? !zeroTime
    : (provenance !== undefined && provenance !== '' && provenance !== 'retained') || zeroTime) {
    throw new Error(`Malformed native catalog ${label}.observation_provenance.`);
  }
  return route as unknown as NativeCatalogRouteModel;
}
function parseSnapshot(value: unknown, label: string): NativeCatalogSnapshot {
  const x = object(value, label); const tools = object(x.tools, `${label}.tools`);
  const route = x.route_model === undefined ? undefined : parseRouteModel(x.route_model, `${label}.route_model`);
  return { config_revision: integer(x.config_revision, `${label}.config_revision`), binding: parseBinding(x.binding, `${label}.binding`, route !== undefined), ...(route === undefined ? {} : { route_model: route }), native_home: parseNativeHome(x.native_home, `native catalog ${label}.native_home`), tools: { digest: text(tools.digest, `${label}.tools.digest`), count: integer(tools.count, `${label}.tools.count`) } };
}
function isZeroSnapshot(value: unknown): boolean {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return value == null;
  const x = value as JsonObject; const binding = x.binding as JsonObject | undefined;
  const tools = x.tools as JsonObject | undefined;
  return x.config_revision === 0 && binding?.model_binding_id === '' && binding?.account_id === ''
    && binding?.route_instance_id === '' && binding?.route_type_id === '' && binding?.route_generation === 0
    && binding?.vendor_model_id === '' && binding?.execution_mode === '' && isEmptyNativeHome(x.native_home)
    && tools?.digest === '' && tools?.count === 0 && x.route_model === undefined;
}
function parseRefresh(value: unknown, label: string): NativeCatalogRefreshState {
  const x = object(value, label); const state = text(x.state, `${label}.state`);
  if (!['pending', 'consumed', 'superseded', 'cancelled'].includes(state)) throw new Error(`Malformed native catalog ${label}.state.`);
  return { command_id: text(x.command_id, `${label}.command_id`), receipt_id: text(x.receipt_id, `${label}.receipt_id`), source_receipt_id: text(x.source_receipt_id, `${label}.source_receipt_id`), source_session_id: text(x.source_session_id, `${label}.source_session_id`), head_id: text(x.head_id, `${label}.head_id`), generation: integer(x.generation, `${label}.generation`), snapshot: parseSnapshot(x.snapshot, `${label}.snapshot`), state: state as NativeCatalogRefreshState['state'], ...(x.operation_id === undefined ? {} : { operation_id: text(x.operation_id, `${label}.operation_id`) }) };
}
function parseOffer(value: unknown): NativeCatalogOffer {
  const x = object(value, 'reply');
  const available = bool(x.available, 'available');
  let snapshot: NativeCatalogSnapshot | null;
  if (!available && isZeroSnapshot(x.snapshot)) snapshot = null;
  else snapshot = parseSnapshot(x.snapshot, 'snapshot');
  return { conversation: parseCoordinate(x.conversation, 'conversation'), available, pending_stale: bool(x.pending_stale, 'pending_stale'), reason: typeof x.reason === 'string' ? x.reason : '', ...(x.fingerprint === undefined ? {} : { fingerprint: text(x.fingerprint, 'fingerprint') }), snapshot, ...(x.source_receipt_id === undefined ? {} : { source_receipt_id: text(x.source_receipt_id, 'source_receipt_id') }), ...(x.source_session_id === undefined ? {} : { source_session_id: text(x.source_session_id, 'source_session_id') }), ...(x.refresh === undefined || x.refresh === null ? {} : { refresh: parseRefresh(x.refresh, 'refresh') }), provider_effect: bool(x.provider_effect, 'provider_effect') };
}
function parseMutation(value: unknown): NativeCatalogMutationReply {
  const x = object(value, 'reply');
  if (x.native_refresh === undefined || x.native_refresh === null) return x as unknown as NativeCatalogMutationReply;
  return { ...x, native_refresh: parseRefresh(x.native_refresh, 'native_refresh') } as unknown as NativeCatalogMutationReply;
}

export interface NativeCatalogClient {
  readonly inspectNativeCatalog: (query: NativeCatalogQuery) => Promise<NativeCatalogOffer>;
  readonly refreshNativeCatalog: (command: NativeCatalogCommand) => Promise<NativeCatalogMutationReply>;
}

export function nativeCatalogRequests(request: Request): NativeCatalogClient {
  return {
    inspectNativeCatalog: (query) => request('query', Schema.NativeCatalog, { ...query }, [Schema.NativeCatalog], 30_000).then(parseOffer),
    refreshNativeCatalog: (command) => request('command', Schema.NativeRefresh, { ...command }, [Schema.NativeRefresh], 30_000).then(parseMutation),
  };
}
