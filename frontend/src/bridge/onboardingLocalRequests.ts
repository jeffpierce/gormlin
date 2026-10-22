import { ONBOARDING_LOCAL, type LocalModelOperation, type LocalModelSetupState, type LocalModelsReply, type LocalPullRequest } from './onboardingLocalWire';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const invalid = (): never => { throw new Error('The host returned an incomplete local-model observation. Read its state again.'); };
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid();
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length <= max ? value : invalid();
const number = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : invalid();
const date = (value: unknown): string => { const result = text(value, 64); return Number.isNaN(Date.parse(result)) ? invalid() : result; };
const optionalText = (value: unknown, max = 2048) => value === undefined ? undefined : text(value, max);

function parse(value: unknown): LocalModelsReply {
  const x = object(value);
  if (x.schema_version !== ONBOARDING_LOCAL || typeof x.inventory_observed !== 'boolean'
    || !Array.isArray(x.models) || x.models.length > 4096) return invalid();
  let operation: LocalModelOperation | undefined;
  if (x.operation !== undefined) {
    const op = object(x.operation);
    if (!['queued', 'running', 'succeeded', 'failed', 'cancelled'].includes(String(op.status))) return invalid();
    if (op.kind !== undefined && !['pull', 'embedding_setup'].includes(String(op.kind))) return invalid();
    const stage = optionalText(op.stage);
    operation = { operation_id: text(op.operation_id, 128), kind: op.kind as LocalModelOperation['kind'], stage, model_binding_id: optionalText(op.model_binding_id), model: text(op.model, 256),
      status: op.status as LocalModelOperation['status'], completed: op.completed === undefined ? 0 : number(op.completed), total: op.total === undefined ? 0 : number(op.total),
      digest: optionalText(op.digest), cause: optionalText(op.cause) ?? '', config_revision: number(op.config_revision), endpoint: text(op.endpoint), observed_at: date(op.observed_at) };
    if (!operation.operation_id || !operation.model || !operation.endpoint || operation.config_revision < 1) return invalid();
  }
  let setup_state: LocalModelSetupState | undefined;
  if (x.setup_state !== undefined) {
    const state = object(x.setup_state);
    const platforms = ['darwin', 'windows', 'linux', 'unsupported'];
    const scopes = ['local', 'external', 'unknown'];
    const installs = ['installed', 'missing', 'unknown', 'not_applicable', 'unsupported'];
    const daemons = ['reachable', 'unreachable', 'unknown'];
    const embeddings = ['present', 'missing', 'unknown'];
    if (!platforms.includes(String(state.platform)) || !scopes.includes(String(state.endpoint_scope))
      || !installs.includes(String(state.install_state)) || !daemons.includes(String(state.daemon_state))
      || !embeddings.includes(String(state.embedding_state)) || typeof state.install_available !== 'boolean'
      || !Array.isArray(state.install_effects) || state.install_effects.length > 32) return invalid();
    setup_state = { platform: state.platform as LocalModelSetupState['platform'], endpoint_scope: state.endpoint_scope as LocalModelSetupState['endpoint_scope'],
      install_state: state.install_state as LocalModelSetupState['install_state'], daemon_state: state.daemon_state as LocalModelSetupState['daemon_state'],
      embedding_state: state.embedding_state as LocalModelSetupState['embedding_state'], configured_model: text(state.configured_model, 256),
      digest: optionalText(state.digest), cause: optionalText(state.cause, 128), minimum_os: optionalText(state.minimum_os, 64),
      install_available: state.install_available, install_effects: state.install_effects.map((effect) => text(effect, 512)) };
  }
  const result: LocalModelsReply = { schema_version: ONBOARDING_LOCAL, model_binding_id: optionalText(x.model_binding_id), config_revision: number(x.config_revision), endpoint: text(x.endpoint),
    inventory_observed: x.inventory_observed, inventory_error: optionalText(x.inventory_error), operation_error: optionalText(x.operation_error),
    observed_at: x.observed_at === undefined ? undefined : date(x.observed_at), operation, setup_state,
    models: x.models.map((raw) => { const model = object(raw); return { id: text(model.id, 1024), digest: optionalText(model.digest) ?? '',
      remote_model: optionalText(model.remote_model), remote_host: optionalText(model.remote_host) }; }) };
  if (result.config_revision < 1 || !result.endpoint || (result.inventory_observed && (!result.observed_at || result.inventory_error))) return invalid();
  return result;
}

export function onboardingLocalRequests(request: Request) {
  return {
    async readOnboardingLocalModels(operation_id?: string, model_binding_id?: string): Promise<LocalModelsReply> {
      const result = parse(await request('query', ONBOARDING_LOCAL, { action: 'read', ...(operation_id ? { operation_id } : {}), ...(model_binding_id ? { model_binding_id } : {}) }, [ONBOARDING_LOCAL], 15_000));
      if ((result.model_binding_id ?? '') !== (model_binding_id ?? '') || (result.operation && (result.operation.model_binding_id ?? '') !== (model_binding_id ?? ''))) return invalid();
      if (operation_id && result.operation && result.operation.operation_id !== operation_id) return invalid();
      return result;
    },
    async readOllamaEmbeddingSetup(operation_id?: string): Promise<LocalModelsReply> {
      const result = parse(await request('query', ONBOARDING_LOCAL, { action: 'read_setup', ...(operation_id ? { operation_id } : {}) }, [ONBOARDING_LOCAL], 30_000));
      if (!result.setup_state || (operation_id && result.operation?.operation_id !== operation_id
        && !(result.operation === undefined && result.operation_error === 'operation_not_found'))) return invalid();
      return result;
    },
    async startOllamaEmbeddingSetup(command_id: string): Promise<LocalModelsReply> {
      const result = parse(await request('command', ONBOARDING_LOCAL, { action: 'install_and_pull_embedding', command_id }, [ONBOARDING_LOCAL], 15_000));
      if (!result.operation || result.operation.operation_id !== command_id || result.operation.kind !== 'embedding_setup') return invalid();
      return result;
    },
    async pullOnboardingLocalModel(input: LocalPullRequest): Promise<LocalModelsReply> {
      const result = parse(await request('command', ONBOARDING_LOCAL, { ...input }, [ONBOARDING_LOCAL], 15_000));
      if (!result.operation || result.operation.operation_id !== input.command_id || result.operation.model !== input.model
        || result.operation.config_revision !== input.expected_revision || (result.operation.model_binding_id ?? '') !== (input.model_binding_id ?? '')) return invalid();
      return result;
    },
    async cancelOnboardingLocalModel(operation_id: string, command_id: string, model_binding_id?: string): Promise<LocalModelsReply> {
      const result = parse(await request('command', ONBOARDING_LOCAL, { action: 'cancel', operation_id, command_id }, [ONBOARDING_LOCAL], 15_000));
      if (!result.operation || result.operation.operation_id !== operation_id || (result.operation.model_binding_id ?? '') !== (model_binding_id ?? '')) return invalid();
      return result;
    },
  };
}
