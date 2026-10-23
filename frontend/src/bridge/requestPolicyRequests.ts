import { Schema } from './schemas';
import type {
  ConfigAccount, ConfigApplyReceipt, ConfigView, ContextCompactionSettings, ExecRuntimeSnapshot, MCPServerView, PalaceAccessLevel, PalaceProfile, PalaceProfileRoles, PalaceToolFaceConfig, RequestLimitRule, RequestLimitScope, RequestPolicyClient, RequestPolicySummary, RequestTargetsView, StandingAgentDefinition, StandingAgentRefusal, StandingAgentSource, TimeLimitRule, TimePolicySummary,
} from './requestPolicyWire';
import { moneyPolicySummaryRequest, parseMoneyLimitRule } from './moneyPolicyWire';
import { parseComposerPermissionTier, parsePermissionTier } from './permissionTierProjection';
import type { PalaceInstructionRef } from './palaceWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type JsonObject = Record<string, unknown>;
const object = (value: unknown, label: string): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`);
  return value as JsonObject;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (!Number.isSafeInteger(value)) throw new Error(`Malformed ${label}.`);
  return value as number;
};
const optionalInteger = (value: unknown, fallback: number): number =>
  typeof value === 'number' && Number.isSafeInteger(value) ? value : fallback;
const finite = (value: unknown, fallback: number): number =>
  typeof value === 'number' && Number.isFinite(value) ? value : fallback;
const contextCompaction = (value: unknown): ContextCompactionSettings => {
  const row = value === undefined ? {} : object(value, 'config.general.context_compaction');
  return {
    blorp_reserve_tokens: optionalInteger(row.blorp_reserve_tokens, 48000),
    window_margin_fraction: finite(row.window_margin_fraction, 0.1),
    warn_at: finite(row.warn_at, 0.9),
    hard_at: finite(row.hard_at, 1),
  };
};
const scope = (value: unknown, label: string): RequestLimitScope => {
  const row = object(value, label);
  return {
    account_id: text(row.account_id, `${label}.account_id`),
    route_instance_id: text(row.route_instance_id, `${label}.route_instance_id`),
    ...(row.model_binding_id === undefined ? {} : { model_binding_id: text(row.model_binding_id, `${label}.model_binding_id`) }),
    ...(row.vendor_model_id === undefined ? {} : { vendor_model_id: text(row.vendor_model_id, `${label}.vendor_model_id`) }),
    ...(row.execution_mode === undefined ? {} : { execution_mode: text(row.execution_mode, `${label}.execution_mode`) }),
    billing_lane_id: text(row.billing_lane_id, `${label}.billing_lane_id`),
    intended_class: text(row.intended_class, `${label}.intended_class`),
  };
};
const sameScope = (a: RequestLimitScope, b: RequestLimitScope): boolean => requestLimitScopeKey(a) === requestLimitScopeKey(b);
export const requestLimitScopeKey = (value: RequestLimitScope): string => JSON.stringify([
  value.account_id, value.route_instance_id, value.model_binding_id ?? '', value.vendor_model_id ?? '',
  value.execution_mode ?? '', value.billing_lane_id, value.intended_class,
]);
const instructionRef = (value: unknown, label: string): PalaceInstructionRef | undefined => {
  if (value == null) return undefined;
  const row = object(value, label); const digest = text(row.digest, `${label}.digest`);
  if (!/^[0-9a-f]{64}$/.test(digest)) throw new Error(`Malformed ${label}.digest.`);
  return { database: text(row.database, `${label}.database`), memory_id: integer(row.memory_id, `${label}.memory_id`), digest };
};
const source = (value: unknown, label: string): StandingAgentSource => {
  const row = object(value, label); const reference = instructionRef(row.reference, label + '.reference');
  const body_digest = text(row.body_digest, label + '.body_digest');
  const definition_digest = text(row.definition_digest, label + '.definition_digest');
  if (!reference || !/^[0-9a-f]{64}$/.test(body_digest) || !/^[0-9a-f]{64}$/.test(definition_digest)) throw new Error(`Malformed ${label}.`);
  return { reference, body_digest, definition_digest, revision: integer(row.revision, label + '.revision'), config_revision: integer(row.config_revision, label + '.config_revision') };
};
const rule = (value: unknown, label: string): RequestLimitRule => {
  const row = object(value, label);
  if (typeof row.enabled !== 'boolean') throw new Error(`Malformed ${label}.enabled.`);
  return {
    policy_id: text(row.policy_id, `${label}.policy_id`), scope: scope(row.scope, `${label}.scope`), enabled: row.enabled,
    request_limit: integer(row.request_limit, `${label}.request_limit`),
    window_start: text(row.window_start, `${label}.window_start`), window_end: text(row.window_end, `${label}.window_end`),
    ...(row.inactive_reason === undefined ? {} : { inactive_reason: text(row.inactive_reason, `${label}.inactive_reason`) }),
  };
};
const timeRule = (value: unknown, label: string): TimeLimitRule => {
  const row = object(value, label);
  if (typeof row.enabled !== 'boolean') throw new Error(`Malformed ${label}.enabled`);
  return { policy_id: text(row.policy_id, `${label}.policy_id`), scope: scope(row.scope, `${label}.scope`), enabled: row.enabled,
    limit_milliseconds: integer(row.limit_milliseconds, `${label}.limit_milliseconds`),
    window_start: text(row.window_start, `${label}.window_start`), window_end: text(row.window_end, `${label}.window_end`),
    ...(row.inactive_reason === undefined ? {} : { inactive_reason: text(row.inactive_reason, `${label}.inactive_reason`) }) };
};
const targetValue = (value: unknown, label: string) => {
  const row = object(value, label);
  return { scope: scope(row.scope, `${label}.scope`), label: text(row.label, `${label}.label`),
    account_label: text(row.account_label, `${label}.account_label`), model: text(row.model, `${label}.model`),
    execution_mode: text(row.execution_mode, `${label}.execution_mode`) };
};
const parseTargets = (value: unknown): RequestTargetsView => {
  const row = object(value, 'request.targets');
  if (!Array.isArray(row.targets) || !['complete', 'partial'].includes(String(row.completeness))) throw new Error('Malformed request targets.');
  return { config_revision: integer(row.config_revision, 'request.targets.config_revision'),
    completeness: row.completeness as 'complete' | 'partial',
    reason: row.reason === undefined ? undefined : text(row.reason, 'request.targets.reason'),
    targets: row.targets.map((item, index) => {
      const target = object(item, `request.targets[${index}]`);
      if (typeof target.current_observed !== 'boolean') throw new Error('Malformed request target observation.');
      return { ...targetValue(target, `request.targets[${index}]`), current_observed: target.current_observed };
    }) };
};
const standingAgent = (value: unknown, label: string): StandingAgentDefinition => {
  const row = object(value, label);
  return { standing_agent_id: text(row.standing_agent_id, label + '.standing_agent_id'), revision: integer(row.revision, label + '.revision'), digest: text(row.digest, label + '.digest'), display_name: text(row.display_name, label + '.display_name'), enabled: typeof row.enabled === 'boolean' ? row.enabled : (() => { throw new Error('Malformed ' + label + '.enabled.'); })(), instructions: text(row.instructions, label + '.instructions'), default_model_binding_id: text(row.default_model_binding_id, label + '.default_model_binding_id'), ...(row.persona == null ? {} : { persona: instructionRef(row.persona, label + '.persona') }), ...(row.role == null ? {} : { role: instructionRef(row.role, label + '.role') }), ...(row.source == null ? {} : { source: source(row.source, label + '.source') }), ...(typeof row.standing === 'boolean' ? { standing: row.standing } : {}), ...(typeof row.model === 'string' ? { model: row.model } : {}), ...(typeof row.contextWindow === 'number' && Number.isSafeInteger(row.contextWindow) ? { contextWindow: row.contextWindow } : {}) };
};
const standingAgentRefusal = (value: unknown, label: string): StandingAgentRefusal => {
  const row = object(value, label);
  return { standing_agent_id: text(row.standing_agent_id, `${label}.standing_agent_id`),
    revision: integer(row.revision, `${label}.revision`), code: text(row.code, `${label}.code`),
    cause: text(row.cause, `${label}.cause`) };
};
const configAccount = (value: unknown, label: string): ConfigAccount => {
  const row = object(value, label);
  if (typeof row.shortname_explicit !== 'boolean' || typeof row.enabled !== 'boolean' || (row.full_input_window !== undefined && typeof row.full_input_window !== 'boolean') || (row.image_generation !== undefined && typeof row.image_generation !== 'boolean')) throw new Error(`Malformed ${label}.`);
  return { account_id: text(row.account_id, `${label}.account_id`), vendor_id: text(row.vendor_id, `${label}.vendor_id`),
    label: text(row.label, `${label}.label`), shortname: text(row.shortname, `${label}.shortname`),
    shortname_explicit: row.shortname_explicit, enabled: row.enabled, full_input_window: row.full_input_window === true, image_generation: row.image_generation === true };
};
const palaceProfile = (value: unknown, label: string): PalaceProfile => {
  const row = object(value, label);
  if (!Array.isArray(row.databases)) throw new Error(`Malformed ${label}.databases.`);
  if (row.standing !== undefined && typeof row.standing !== 'boolean') throw new Error(`Malformed ${label}.standing.`);
  let roles: PalaceProfileRoles | undefined;
  if (row.roles !== undefined && row.roles !== null) {
    const value = object(row.roles, `${label}.roles`);
    const role = (name: keyof PalaceProfileRoles) => value[name] === undefined ? '' : text(value[name], `${label}.roles.${name}`);
    roles = { personal: role('personal'), shared: role('shared'), about: role('about'), project: role('project'), sessions: role('sessions'), handoff: role('handoff') };
  }
  return { name: text(row.name, `${label}.name`), databases: row.databases.map((db, index) => text(db, `${label}.databases[${index}]`)), standing: row.standing === true, ...(roles === undefined ? {} : { roles }) };
};
const stringMap = (value: unknown, label: string): Readonly<Record<string, string>> | undefined => {
  if (value === undefined || value === null) return undefined;
  const row = object(value, label);
  return Object.fromEntries(Object.entries(row).map(([key, item]) => [key, text(item, `${label}.${key}`)]));
};
const mcpServerView = (value: unknown, label: string): MCPServerView => {
  const row = object(value, label);
  const transport = text(row.transport, `${label}.transport`);
  if (transport !== 'stdio' && transport !== 'streamable-http' && transport !== 'sse') throw new Error(`Malformed ${label}.transport.`);
  if (typeof row.enabled !== 'boolean') throw new Error(`Malformed ${label}.enabled.`);
  const strings = (key: string) => {
    const items = row[key];
    if (items === undefined || items === null) return undefined;
    if (!Array.isArray(items)) throw new Error(`Malformed ${label}.${key}.`);
    return items.map((item, index) => text(item, `${label}.${key}[${index}]`));
  };
  const environmentKeys = strings('environment_keys') ?? [];
  const args = strings('arguments'); const environmentFrom = stringMap(row.environment_from, `${label}.environment_from`);
  const headers = stringMap(row.header_environment, `${label}.header_environment`);
  if (row.url_redacted !== undefined && typeof row.url_redacted !== 'boolean') throw new Error(`Malformed ${label}.url_redacted.`);
  return {
    name: text(row.name, `${label}.name`), enabled: row.enabled, transport,
    ...(row.command === undefined ? {} : { command: text(row.command, `${label}.command`) }),
    ...(args === undefined ? {} : { arguments: args }),
    ...(row.working_directory === undefined ? {} : { working_directory: text(row.working_directory, `${label}.working_directory`) }),
    ...(row.url === undefined ? {} : { url: text(row.url, `${label}.url`) }),
    ...(environmentFrom === undefined ? {} : { environment_from: environmentFrom }),
    ...(headers === undefined ? {} : { header_environment: headers }),
    ...(row.bearer_token_environment === undefined ? {} : { bearer_token_environment: text(row.bearer_token_environment, `${label}.bearer_token_environment`) }),
    environment_keys: environmentKeys,
    url_redacted: row.url_redacted === true,
  };
};
const execRuntimeSnapshot = (value: unknown): ExecRuntimeSnapshot => {
  const row = object(value, 'config.exec_runtime_state');
  if (!Array.isArray(row.runtimes)) throw new Error('Malformed config.exec_runtime_state.runtimes.');
  const observed_at = text(row.observed_at, 'config.exec_runtime_state.observed_at');
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(observed_at) || !Number.isFinite(Date.parse(observed_at))) throw new Error('Malformed config.exec_runtime_state.observed_at.');
  return { config_revision: integer(row.config_revision, 'config.exec_runtime_state.config_revision'), observed_at,
    runtimes: row.runtimes.map((item, index) => {
      const label = `config.exec_runtime_state.runtimes[${index}]`;
      const runtime = object(item, label);
      return { runtime_id: text(runtime.runtime_id, `${label}.runtime_id`), state: text(runtime.state, `${label}.state`),
        ...(runtime.executable === undefined ? {} : { executable: text(runtime.executable, `${label}.executable`) }),
        ...(runtime.source === undefined ? {} : { source: text(runtime.source, `${label}.source`) }),
        ...(runtime.cause === undefined ? {} : { cause: text(runtime.cause, `${label}.cause`) }) };
    }) };
};
const onboardingPreference = (value: unknown): '' | 'completed' | 'skipped' => {
 if(value===undefined||value===''||value==='completed'||value==='skipped') return value??'';
 throw Object.assign(new Error('Malformed config.general.onboarding.'), { code: 'onboarding_value_invalid' });
};
const pageAccessibilityPolicy = (value: unknown): '' | 'auto' | 'none' => {
  if (value === undefined || value === '' || value === 'auto' || value === 'none') return value ?? '';
  throw Object.assign(new Error('Malformed config.general.page_accessibility_policy.'), { code: 'page_accessibility_value_invalid' });
};
const parseConfig = (value: unknown): ConfigView => {
  const row = object(value, 'config');
  if (!Array.isArray(row.rules) || (row.time_rules !== undefined && !Array.isArray(row.time_rules)) || (row.money_rules !== undefined && !Array.isArray(row.money_rules)) || !Array.isArray(row.debug_modules) || (row.skills_directories !== undefined && !Array.isArray(row.skills_directories)) || (row.palace_tool_faces !== undefined && row.palace_tool_faces !== null && !Array.isArray(row.palace_tool_faces)) || (row.palace_profiles !== undefined && row.palace_profiles !== null && !Array.isArray(row.palace_profiles)) || (row.mcp_servers !== undefined && row.mcp_servers !== null && !Array.isArray(row.mcp_servers)) || (row.debug_module_registry !== undefined && !Array.isArray(row.debug_module_registry)) || !Array.isArray(row.standing_agents)
    || (row.standing_agent_refusals !== undefined && !Array.isArray(row.standing_agent_refusals))
    || (row.accounts !== undefined && !Array.isArray(row.accounts)) || (row.review_co_author_lines !== undefined && !Array.isArray(row.review_co_author_lines))) throw new Error('Malformed config collections.');
  const generalRow = row.general === undefined ? {} : object(row.general, 'config.general');
  const runtimeMap = row.exec_runtimes === undefined || row.exec_runtimes === null ? {} : object(row.exec_runtimes, 'config.exec_runtimes');
  const exec_runtimes = Object.fromEntries(Object.entries(runtimeMap).map(([id, path]) => [id, text(path, `config.exec_runtimes.${id}`)]));
  const composer = row.composer === undefined ? undefined : object(row.composer, 'config.composer');
  const holdMS = composer === undefined ? 1500 : integer(composer.send_hold_ms, 'config.composer.send_hold_ms');
  if (holdMS < 0 || holdMS > 2147483647) throw new Error('Malformed config.composer.send_hold_ms.');
  const faces: PalaceToolFaceConfig[] = (Array.isArray(row.palace_tool_faces) ? row.palace_tool_faces : []).map((item, index) => {
    const label = `config.palace_tool_faces[${index}]`; const face = object(item, label);
    if (!Array.isArray(face.families)) throw new Error(`Malformed ${label}.families.`);
    const access = face.access === undefined || face.access === null ? {} : object(face.access, `${label}.access`);
    const rawDefault = access.default;
    if (face.enabled !== undefined && typeof face.enabled !== 'boolean') throw new Error(`Malformed ${label}.enabled.`);
    if (face.hook_enabled !== undefined && typeof face.hook_enabled !== 'boolean') throw new Error(`Malformed ${label}.hook_enabled.`);
    const level = (value: unknown, key: string): PalaceAccessLevel => {
      if (value === 'none' || value === 'read' || value === 'write') return value;
      throw new Error(`Malformed ${key}; expected none, read or write.`);
    };
    const databases = access.databases === undefined ? {} : object(access.databases, `${label}.access.databases`);
    return { id: text(face.id, `${label}.id`), enabled: face.enabled === true, label: text(face.label, `${label}.label`),
      listen: text(face.listen, `${label}.listen`), families: face.families.map((family, familyIndex) => text(family, `${label}.families[${familyIndex}]`)),
      hook_enabled: face.hook_enabled === true,
      access: { ...(rawDefault === undefined || rawDefault === '' ? {} : { default: level(rawDefault, `${label}.access.default`) }),
        databases: Object.fromEntries(Object.entries(databases).map(([name, value]) => [name, level(value, `${label}.access.databases.${name}`)])) } };
  });
  return {
    composer: { send_hold_ms: holdMS }, composer_permission_tier: parseComposerPermissionTier(row.composer_permission_tier),
    exec_runtimes,
    ...(row.exec_runtime_state === undefined || row.exec_runtime_state === null ? {} : { exec_runtime_state: execRuntimeSnapshot(row.exec_runtime_state) }),
    revision: integer(row.revision, 'config.revision'), rules: row.rules.map((item, index) => rule(item, `config.rules[${index}]`)),
    time_rules: (Array.isArray(row.time_rules) ? row.time_rules : []).map((item, index) => timeRule(item, `config.time_rules[${index}]`)),
    money_rules: (Array.isArray(row.money_rules) ? row.money_rules : []).map((item, index) => parseMoneyLimitRule(item, `config.money_rules[${index}]`)),
    debug_modules: row.debug_modules.map((item) => text(item, 'config.debug_module')),
    skills_directories: Array.isArray(row.skills_directories) ? row.skills_directories.map((item) => text(item, 'config.skills_directory')) : [],
    palace_tool_faces: faces,
    palace_profiles: Array.isArray(row.palace_profiles) ? row.palace_profiles.map((item, index) => palaceProfile(item, `config.palace_profiles[${index}]`)) : [],
    mcp_servers: Array.isArray(row.mcp_servers) ? row.mcp_servers.map((item, index) => mcpServerView(item, `config.mcp_servers[${index}]`)) : [], review_co_author_lines: Array.isArray(row.review_co_author_lines) ? row.review_co_author_lines.map((item, index) => text(item, `config.review_co_author_lines[${index}]`)) : [],
    debug_module_registry: Array.isArray(row.debug_module_registry) ? row.debug_module_registry.map((item) => text(item, 'config.debug_module_registry')) : [],
    accounts: Array.isArray(row.accounts) ? row.accounts.map((item, index) => configAccount(item, `config.accounts[${index}]`)) : [],
    standing_agents: row.standing_agents.map((item, index) => standingAgent(item, 'config.standing_agents[' + index + ']')),
    standing_agent_refusals: Array.isArray(row.standing_agent_refusals) ? row.standing_agent_refusals.map((item, index) => standingAgentRefusal(item, `config.standing_agent_refusals[${index}]`)) : [],
    general: { default_permission_tier: parsePermissionTier(generalRow.default_permission_tier, 'config.general.default_permission_tier'), show_thinking_by_default: typeof generalRow.show_thinking_by_default === 'boolean' ? generalRow.show_thinking_by_default : null, browser_sidebar_collapsed_by_default: typeof generalRow.browser_sidebar_collapsed_by_default === 'boolean' ? generalRow.browser_sidebar_collapsed_by_default : null, browser_search_url_prefix: typeof generalRow.browser_search_url_prefix === 'string' ? generalRow.browser_search_url_prefix : '', browser_sidebar_width: optionalInteger(generalRow.browser_sidebar_width, 0), onboarding:onboardingPreference(generalRow.onboarding), page_accessibility_policy:pageAccessibilityPolicy(generalRow.page_accessibility_policy), workspace_root: typeof generalRow.workspace_root === 'string' ? generalRow.workspace_root : '', browser_homepage: typeof generalRow.browser_homepage === 'string' ? generalRow.browser_homepage : '', logging_level: typeof generalRow.logging_level === 'string' ? generalRow.logging_level : '', logging_format: typeof generalRow.logging_format === 'string' ? generalRow.logging_format : 'json', logging_file_path: typeof generalRow.logging_file_path === 'string' ? generalRow.logging_file_path : '', logging_retention_budget_bytes: optionalInteger(generalRow.logging_retention_budget_bytes, 1073741824), session_mode: typeof generalRow.session_mode === 'string' ? generalRow.session_mode : '', max_tokens: optionalInteger(generalRow.max_tokens, 0), thinking_level: typeof generalRow.thinking_level === 'string' ? generalRow.thinking_level : '', temperature: typeof generalRow.temperature === 'number' && Number.isFinite(generalRow.temperature) ? generalRow.temperature : 1, editor_executable: typeof generalRow.editor_executable === 'string' ? generalRow.editor_executable : '', editor_arguments: Array.isArray(generalRow.editor_arguments) ? generalRow.editor_arguments.filter((value): value is string => typeof value === 'string') : [], memory_database_directory: typeof generalRow.memory_database_directory === 'string' ? generalRow.memory_database_directory : '', memory_default_database: typeof generalRow.memory_default_database === 'string' ? generalRow.memory_default_database : '', memory_embedding_ollama_url: typeof generalRow.memory_embedding_ollama_url === 'string' ? generalRow.memory_embedding_ollama_url : '', memory_embedding_model: typeof generalRow.memory_embedding_model === 'string' ? generalRow.memory_embedding_model : '', memory_embedding_keep_alive: typeof generalRow.memory_embedding_keep_alive === 'string' ? generalRow.memory_embedding_keep_alive : '', memory_embedding_timeout: optionalInteger(generalRow.memory_embedding_timeout, 0), context_compaction: contextCompaction(generalRow.context_compaction), cron_enabled: typeof generalRow.cron_enabled === 'boolean' ? generalRow.cron_enabled : true },
  };
};
const parseReceipt = (value: unknown): ConfigApplyReceipt => {
  const row = object(value, 'config.apply');
  if (row.resulting_revision !== null && row.resulting_revision !== undefined && !Number.isSafeInteger(row.resulting_revision)) throw new Error('Malformed config.apply.resulting_revision.');
  if (!Array.isArray(row.consumer_errors)) throw new Error('Malformed config.apply.consumer_errors.');
  return {
    command_id: text(row.command_id, 'receipt.command_id'), receipt_id: text(row.receipt_id, 'receipt.receipt_id'),
    expected_revision: integer(row.expected_revision, 'receipt.expected_revision'), observed_revision: integer(row.observed_revision, 'receipt.observed_revision'),
    resulting_revision: row.resulting_revision === undefined ? null : row.resulting_revision as number | null,
    outcome: text(row.outcome, 'receipt.outcome'), error_code: typeof row.error_code === 'string' ? row.error_code : undefined,
    message: text(row.message, 'receipt.message'), created_at: text(row.created_at, 'receipt.created_at'), consumer_errors: row.consumer_errors.map((item) => text(item, 'receipt.consumer_error')),
  };
};
const parseSummary = (value: unknown): RequestPolicySummary => {
  const row = object(value, 'policy.summary');
  return {
    scope: scope(row.scope, 'summary.scope'), window_start: text(row.window_start, 'summary.window_start'), window_end: text(row.window_end, 'summary.window_end'), as_of: text(row.as_of, 'summary.as_of'),
    occupied: integer(row.occupied, 'summary.occupied'), possible_effect: integer(row.possible_effect, 'summary.possible_effect'), reserved: integer(row.reserved, 'summary.reserved'), held: integer(row.held, 'summary.held'), released: integer(row.released, 'summary.released'), completeness: text(row.completeness, 'summary.completeness'), reason: text(row.reason, 'summary.reason'),
  };
};
const parseTimeSummary = (value: unknown): TimePolicySummary => {
  const row = object(value, 'time.policy.summary');
  if (typeof row.complete !== 'boolean' || typeof row.has_more !== 'boolean' || !Array.isArray(row.gaps)) throw new Error('Malformed elapsed-time summary.');
  return { scope: scope(row.scope, 'time.summary.scope'), window_start: text(row.window_start, 'time.summary.window_start'),
    window_end: text(row.window_end, 'time.summary.window_end'), as_of: text(row.as_of, 'time.summary.as_of'),
    revision: integer(row.revision, 'time.summary.revision'), elapsed_milliseconds: integer(row.elapsed_milliseconds, 'time.summary.elapsed_milliseconds'),
    complete: row.complete, scanned_attempts: integer(row.scanned_attempts, 'time.summary.scanned_attempts'),
    qualified_intervals: integer(row.qualified_intervals, 'time.summary.qualified_intervals'), open_intervals: integer(row.open_intervals, 'time.summary.open_intervals'),
    no_effect_attempts: integer(row.no_effect_attempts, 'time.summary.no_effect_attempts'), has_more: row.has_more,
    gaps: row.gaps.map((item, index) => { const gap = object(item, `time.summary.gaps[${index}]`);
      if (!Array.isArray(gap.sample_attempt_ids)) throw new Error('Malformed elapsed-time gap sample IDs.');
      return { reason: text(gap.reason, `time.summary.gaps[${index}].reason`), attempt_count: integer(gap.attempt_count, `time.summary.gaps[${index}].attempt_count`),
        sample_attempt_ids: gap.sample_attempt_ids.map((id, sample) => text(id, `time.summary.gaps[${index}].sample_attempt_ids[${sample}]`)) };
    }) };
};
export function requestPolicyRequests(request: Request): RequestPolicyClient {
  return {
    async readConfig(conversationId) {
      return parseConfig(await request('query', Schema.ConfigRead, { ...(conversationId ? { conversation_id: conversationId } : {}) }, [Schema.ConfigRead], 30_000));
    },
    async readRequestTargets() {
      return parseTargets(await request('query', Schema.RequestTargetsRead, {}, [Schema.RequestTargetsRead], 30_000));
    },
    async applyConfig(payload) {
      const command_id = payload.command_id ?? crypto.randomUUID();
      const receipt = parseReceipt(await request('command', Schema.ConfigApply, { command_id, expected_revision: payload.expected_revision, patch: payload.patch }, [Schema.ConfigApply], 30_000));
      if (receipt.outcome === 'applied') window.dispatchEvent(new Event('gormlin.config.changed'));
      return receipt;
    },
    async policySummary(payload) {
      const start = Date.parse(payload.window_start); const end = Date.parse(payload.window_end);
      if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) throw new Error('The policy summary window must be explicit UTC and have a positive duration.');
      const reply = parseSummary(await request('query', Schema.RequestPolicySummary, payload as unknown as Record<string, unknown>, [Schema.RequestPolicySummary], 30_000));
      if (!sameScope(reply.scope, payload.scope) || Date.parse(reply.window_start) !== start || Date.parse(reply.window_end) !== end) throw new Error('The policy summary reply does not match the requested scope or UTC window.');
      return reply;
    },
    async timePolicySummary(payload) {
      const start = Date.parse(payload.window_start); const end = Date.parse(payload.window_end);
      if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) throw new Error('The elapsed-time summary window must be explicit UTC and have a positive duration.');
      const reply = parseTimeSummary(await request('query', Schema.TimePolicySummary, payload as unknown as Record<string, unknown>, [Schema.TimePolicySummary], 30_000));
      if (!sameScope(reply.scope, payload.scope) || Date.parse(reply.window_start) !== start || Date.parse(reply.window_end) !== end) throw new Error('The elapsed-time summary reply does not match the requested scope or UTC window.');
      return reply;
    },
    moneyPolicySummary: (payload) => moneyPolicySummaryRequest(request, Schema.MoneyPolicySummary, payload),
  };
}
export { scope as parseRequestLimitScope, rule as parseRequestLimitRule, timeRule as parseTimeLimitRule, parseSummary as parseRequestPolicySummary, parseTimeSummary as parseTimePolicySummary };
