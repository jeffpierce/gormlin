/**
 * Page side of contracts/catalog/source-models.v1.md.
 * Lists a discovered source's models so a model is picked, never typed. The
 * request carries only the coordinates of one gormlin.credential-discovery.v1
 * row and never a credential; the host resolves the credential itself and no
 * credential value appears in the reply.
 */
import { SOURCE_MODELS, type SourceModelsCause, type SourceModelsReply, type SourceModelsRequest } from './sourceModelsWire';
import type { DiscoveredModel } from './providerModelsWire';
import { parseModelFactFields } from './modelCapabilities';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export type SourceModelsReplyGuard = 'reply_object' | 'required_text' | 'optional_text' | 'optional_count' | 'observed_at'
  | 'model_object' | 'model_methods' | 'reply_header' | 'reply_cause' | 'inventory_consistency'
  | 'account_identity' | 'account_route_coordinates' | 'account_credential_coordinates'
  | 'account_observation_coordinates' | 'account_success_coordinates' | 'discovery_coordinates'
  | 'request_form' | 'reply_identity' | 'optional_age' | 'served_from';

export class SourceModelsReplyError extends Error {
  readonly guard: SourceModelsReplyGuard;
  constructor(guard: SourceModelsReplyGuard) {
    super('The host returned an incomplete model listing. List the source again.');
    this.name = 'SourceModelsReplyError';
    this.guard = guard;
  }
}

const CAUSES: readonly SourceModelsCause[] = ['credential-absent', 'credential-unreadable', 'credential-rejected', 'provider-unavailable', 'inventory-invalid', 'unsupported'];

const invalid = (guard: SourceModelsReplyGuard): never => { throw new SourceModelsReplyError(guard); };
const object = (value: unknown, guard: SourceModelsReplyGuard = 'reply_object'): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid(guard);
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length > 0 && value.length <= max ? value : invalid('required_text');
const optionalText = (value: unknown, max = 2048): string | undefined => value === undefined || value === '' ? undefined
  : typeof value === 'string' && value.length <= max ? value : invalid('optional_text');
const optionalCount = (value: unknown): number | undefined => value === undefined ? undefined
  : typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : invalid('optional_count');
const optionalAge = (value: unknown): string | undefined => value === undefined ? undefined
  : typeof value === 'string' && /^\d+(?:\.\d+)?(?:ms|s|m|h)$/.test(value) ? value : invalid('optional_age');
const date = (value: unknown): string => { const result = text(value, 64); return Number.isNaN(Date.parse(result)) ? invalid('observed_at') : result; };

function parseModel(value: unknown): DiscoveredModel {
  const model = object(value, 'model_object');
  const methods = model.methods === undefined ? undefined
    : Array.isArray(model.methods) && model.methods.length <= 64 ? model.methods.map((method) => text(method, 128)) : invalid('model_methods');
  const facts = parseModelFactFields(model);
  return { id: text(model.id, 1024),
    ...(optionalText(model.display_name, 512) === undefined ? {} : { display_name: optionalText(model.display_name, 512) as string }),
    ...(methods === undefined ? {} : { methods }),
    ...(optionalCount(model.input_token_limit) === undefined ? {} : { input_token_limit: optionalCount(model.input_token_limit) as number }),
    ...(optionalCount(model.output_token_limit) === undefined ? {} : { output_token_limit: optionalCount(model.output_token_limit) as number }),
    ...(optionalText(model.digest, 1024) === undefined ? {} : { digest: optionalText(model.digest, 1024) as string }),
    ...(optionalText(model.remote_model, 1024) === undefined ? {} : { remote_model: optionalText(model.remote_model, 1024) as string }),
    ...(optionalText(model.remote_host) === undefined ? {} : { remote_host: optionalText(model.remote_host) as string }),
    ...(optionalText(model.unavailable_reason, 512) === undefined ? {} : { unavailable_reason: optionalText(model.unavailable_reason, 512) as string }),
    ...facts };
}

function parse(value: unknown, input: SourceModelsRequest): SourceModelsReply {
  const reply = object(value);
  if (reply.schema_version !== SOURCE_MODELS || typeof reply.inventory_observed !== 'boolean'
    || !Array.isArray(reply.models) || reply.models.length > 4096) return invalid('reply_header');
  const cause = reply.cause_type === undefined ? undefined : reply.cause_type as SourceModelsCause;
  if (cause !== undefined && !CAUSES.includes(cause)) return invalid('reply_cause');
  // inventory_observed false always carries a cause and an empty list; true never carries one.
  if (reply.inventory_observed === (cause !== undefined)) return invalid('inventory_consistency');
  if (!reply.inventory_observed && reply.models.length > 0) return invalid('inventory_consistency');
  const accountReply = 'account_id' in input;
  const accountId = optionalText(reply.account_id, 256);
  const routeType = optionalText(reply.route_type_id, 256);
  const routeInstance = optionalText(reply.route_instance_id, 256);
  const routeGeneration = optionalCount(reply.route_generation);
  const configRevision = optionalCount(reply.config_revision);
  const credentialReference = optionalText(reply.credential_reference_id, 256);
  const credentialGeneration = optionalCount(reply.credential_generation);
  const observationId = optionalText(reply.observation_id, 256);
  const servedFrom = reply.served_from === undefined ? undefined
    : reply.served_from === 'retained' || reply.served_from === 'coalesced' ? reply.served_from : invalid('served_from');
  const age = optionalAge(reply.age);
  if (accountReply) {
    const hasRoute = [routeType, routeInstance, routeGeneration].some((value) => value !== undefined);
    const completeRoute = Boolean(routeType && routeInstance && routeGeneration);
    const completeCredential = Boolean(credentialReference && credentialGeneration !== undefined && credentialGeneration > 0);
    const completeCoordinates = completeRoute && configRevision !== undefined && completeCredential;
    const completeFailedObservation = completeRoute && configRevision !== undefined && credentialReference !== undefined;
    if (accountId !== input.account_id || text(reply.source_id, 256) !== `account:${input.account_id}`) return invalid('account_identity');
    if (hasRoute && !completeRoute) return invalid('account_route_coordinates');
    if (credentialGeneration !== undefined && (!credentialReference || credentialGeneration < 1)) return invalid('account_credential_coordinates');
    if (reply.inventory_observed && !completeCredential) return invalid('account_success_coordinates');
    if (observationId !== undefined && !(reply.inventory_observed ? completeCoordinates : completeFailedObservation)) return invalid('account_observation_coordinates');
    if (reply.inventory_observed && (observationId === undefined
      || (input.route_instance_id !== undefined && routeInstance !== input.route_instance_id))) return invalid('account_success_coordinates');
    if ((routeGeneration !== undefined && routeGeneration < 1) || (configRevision !== undefined && configRevision < 1)) return invalid('account_route_coordinates');
  } else if (accountId !== undefined || routeType !== undefined || routeInstance !== undefined
    || routeGeneration !== undefined || configRevision !== undefined || credentialReference !== undefined
    || credentialGeneration !== undefined || observationId !== undefined) return invalid('discovery_coordinates');
  return { schema_version: SOURCE_MODELS, command_id: text(reply.command_id, 128), source_id: text(reply.source_id, 256),
    ...(accountReply ? { account_id: accountId as string, route_type_id: routeType as string,
      route_instance_id: routeInstance as string, route_generation: routeGeneration as number,
      config_revision: configRevision as number, credential_reference_id: credentialReference as string,
      credential_generation: credentialGeneration as number,
      ...(observationId === undefined ? {} : { observation_id: observationId }) } : {}),
    observed_at: date(reply.observed_at), models: reply.models.map(parseModel), inventory_observed: reply.inventory_observed,
    ...(cause === undefined ? {} : { cause_type: cause }),
    // A fixed host token that refines the cause; anything else is dropped.
    ...(cause !== undefined && typeof reply.cause_detail === 'string' && /^[a-z0-9_]{1,64}$/.test(reply.cause_detail)
      ? { cause_detail: reply.cause_detail } : {}),
    ...(servedFrom === undefined ? {} : { served_from: servedFrom }),
    ...(age === undefined ? {} : { age }) };
}

export function sourceModelsRequests(request: Request) {
  return {
    /** List one discovered source's models. A returned model is a candidate to pick, not a binding. */
    async listSourceModels(input: SourceModelsRequest): Promise<SourceModelsReply> {
      const isAccount = 'account_id' in input;
      if (isAccount ? Object.keys(input).some((key) => !['command_id', 'account_id', 'route_instance_id', 'force'].includes(key))
        : Object.keys(input).some((key) => !['command_id', 'source_id', 'provider', 'kind', 'env_name', 'endpoint'].includes(key))) return invalid('request_form');
      if (isAccount && 'force' in input && typeof input.force !== 'boolean') return invalid('request_form');
      const reply = parse(await request('command', SOURCE_MODELS, { ...input }, [SOURCE_MODELS], 25_000), input);
      if (reply.command_id !== input.command_id || (isAccount
        ? reply.account_id !== input.account_id : reply.source_id !== input.source_id)) return invalid('reply_identity');
      return reply;
    },
  };
}
