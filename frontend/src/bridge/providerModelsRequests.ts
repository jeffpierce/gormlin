import { MODEL_READ, MODEL_REFRESH, type ModelReply, type ModelRouteBinding, type ModelObservation, type DiscoveredModel } from './providerModelsWire';
import { providerEnrollmentRequests } from './providerEnrollmentRequests';
import { providerRouteEnrollmentRequests } from './providerRouteEnrollmentRequests';
import { parseModelFactFields } from './modelCapabilities';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const malformed = (): never => { throw new Error('The host returned an invalid model inventory. Read the inventory again.'); };
function object(x: unknown): ObjectValue { return x !== null && typeof x === 'object' && !Array.isArray(x) ? x as ObjectValue : malformed(); }
function text(x: unknown, max = 512): string { return typeof x === 'string' && x.length <= max ? x : malformed(); }
function integer(x: unknown): number { return typeof x === 'number' && Number.isSafeInteger(x) && x >= 0 ? x : malformed(); }
function bool(x: unknown): boolean { return typeof x === 'boolean' ? x : malformed(); }
function date(x: unknown): string { const s = text(x, 64); return Number.isNaN(Date.parse(s)) ? malformed() : s; }
const optionalText = (x: unknown, max = 512): string | undefined => x == null ? undefined : text(x, max);
const optionalInt = (x: unknown): number | undefined => x == null ? undefined : integer(x);
function list(x: unknown, max: number): readonly unknown[] { return Array.isArray(x) && x.length <= max ? x : malformed(); }
function binding(value: unknown): ModelRouteBinding {
  const x = object(value), mode = x.execution_mode;
  if (mode !== 'ordinary' && mode !== 'native_agent') return malformed();
  return { model_binding_id: text(x.model_binding_id, 256), account_id: text(x.account_id, 256),
    route_instance_id: text(x.route_instance_id, 256), route_type_id: text(x.route_type_id, 256),
    route_generation: integer(x.route_generation), vendor_model_id: text(x.vendor_model_id, 256), execution_mode: mode };
}
function model(value: unknown): DiscoveredModel {
  const x = object(value);
  return { id: text(x.id, 256), display_name: optionalText(x.display_name),
    methods: x.methods == null ? undefined : list(x.methods, 64).map((v) => text(v, 128)),
    input_token_limit: optionalInt(x.input_token_limit), output_token_limit: optionalInt(x.output_token_limit),
    digest: optionalText(x.digest), remote_model: optionalText(x.remote_model, 256), remote_host: optionalText(x.remote_host, 2048), unavailable_reason: optionalText(x.unavailable_reason, 2048),
    ...parseModelFactFields(x) };
}
function observation(value: unknown): ModelObservation | undefined {
  if (value == null) return undefined;
  const x = object(value), outcome = x.outcome;
  if (outcome !== 'success' && outcome !== 'failed' && outcome !== 'unavailable') return malformed();
  const models = x.models == null ? undefined : list(x.models, 4096).map(model);
  const count = integer(x.model_count);
  if (models !== undefined && models.length !== count) return malformed();
  return { observation_id: text(x.observation_id, 256), started_at: date(x.started_at), finished_at: x.finished_at == null ? undefined : date(x.finished_at),
    configuration_revision: integer(x.configuration_revision), binding: binding(x.binding),
    credential_reference: text(x.credential_reference, 256), credential_generation: integer(x.credential_generation),
    outcome, cause: text(x.cause, 256), models, model_count: count, provider_request_id: optionalText(x.provider_request_id) };
}
function parse(value: unknown, schema: ModelReply['schema_version'], requested: ModelRouteBinding): ModelReply {
  const x = object(value), s = object(x.snapshot), exact = binding(s.requested_binding);
  if (x.schema_version !== schema || Object.keys(requested).some((k) => requested[k as keyof ModelRouteBinding] !== exact[k as keyof ModelRouteBinding])) return malformed();
  const latest = observation(s.latest_attempt), success = observation(s.last_success);
  if (success && (success.outcome !== 'success' || !success.finished_at || success.model_count > 0 && !success.models)) return malformed();
  return { schema_version: schema, refresh: observation(x.refresh), snapshot: {
    requested_binding: exact, observed_configuration_revision: integer(s.observed_configuration_revision),
    current: bool(s.current), refreshing: bool(s.refreshing), stale: bool(s.stale), latest_attempt: latest, last_success: success } };
}
export function providerModelsRequests(request: Request) {
  return {
    ...providerEnrollmentRequests(request),
    ...providerRouteEnrollmentRequests(request),
    async readProviderModels(binding: ModelRouteBinding): Promise<ModelReply> {
      return parse(await request('query', MODEL_READ, { binding }, [MODEL_READ], 10_000), MODEL_READ, binding);
    },
    async refreshProviderModels(binding: ModelRouteBinding, expected_revision: number): Promise<ModelReply> {
      return parse(await request('command', MODEL_REFRESH, { binding, expected_revision }, [MODEL_REFRESH], 45_000), MODEL_REFRESH, binding);
    },
  };
}
