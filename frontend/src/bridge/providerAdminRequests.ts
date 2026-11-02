import { PROVIDER_TOPOLOGY_SCHEMA, type ProviderTopologyPayload } from './providerAdminWire';
import { parseCompatRouteView } from './compatProbeWire';
import { parseNativeHome } from './nativeHomeWire';
import { parsePlanCreditProjection } from './planCreditWire';
const compatField = (value: unknown) => { const view = parseCompatRouteView(value); return view ? { compat: view } : {}; };

type JsonObject = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: JsonObject, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

const object = (value: unknown, label: string): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed provider topology ${label}.`);
  return value as JsonObject;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed provider topology ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error(`Malformed provider topology ${label}.`);
  return value;
};
const bool = (value: unknown, label: string): boolean => {
  if (typeof value !== 'boolean') throw new Error(`Malformed provider topology ${label}.`);
  return value;
};
const optionalText = (value: unknown, label: string): string | undefined => value === undefined || value === null ? undefined : text(value, label);
const optionalInteger = (value: unknown, label: string): number | undefined => value === undefined || value === null ? undefined : integer(value, label);
const optionalBool = (value: unknown, label: string): boolean | undefined => value === undefined || value === null ? undefined : bool(value, label);
const list = (value: unknown, label: string): readonly unknown[] => {
  if (!Array.isArray(value) || value.length > 4096) throw new Error(`Malformed provider topology ${label}.`);
  return value;
};
const oneOf = <T extends string>(value: unknown, values: readonly T[], label: string): T => {
  const candidate = text(value, label);
  if (!values.includes(candidate as T)) throw new Error(`Malformed provider topology ${label}.`);
  return candidate as T;
};
const executionModes = ['ordinary', 'native_agent'] as const;
const states = ['configured', 'active', 'held', 'closed', 'unavailable', 'revision_mismatch'] as const;
const bindingStatuses = ['configured', 'activated', 'held'] as const;
const sourceClasses = ['environment', 'pasted_key', 'sign_in_file', 'local_endpoint'] as const;
const signInStates = ['chatgpt', 'not_signed_in', 'not_chatgpt', 'unreadable'] as const;
const signInNotices = ['not_signed_in', 'not_chatgpt', 'unreadable', 'shared_sign_in', 'shared_login', 'login_changed'] as const;
const readinessValues = ['ready', 'needs_attention', 'not_checked'] as const;
const credentialEvidenceValues = ['resolved', 'missing', 'failed'] as const;
const planCreditPlans = ['free', 'pro', 'max', 'team', 'custom'] as const;
/** A Codex sign-in's observed state and payer notice. A value this build does not know is left out, never fatal. */
const known = <T extends string>(value: unknown, values: readonly T[]): T | undefined =>
  typeof value === 'string' && values.includes(value as T) ? value as T : undefined;
const parseSignIn = (x: JsonObject) => {
  const state = known(x.sign_in_state, signInStates);
  const cause = known(x.sign_in_notice_cause, signInNotices);
  return {
    ...(state === undefined ? {} : { sign_in_state: state }),
    ...optionalField(x, 'sign_in_login', optionalText), ...optionalField(x, 'sign_in_login_since', optionalText),
    ...optionalField(x, 'sign_in_previous_login', optionalText), ...optionalField(x, 'sign_in_login_changed_at', optionalText),
    ...optionalField(x, 'sign_in_notice', optionalText), ...optionalField(x, 'access_expires_at', optionalText), ...optionalField(x, 'expiry_cause', optionalText), ...(cause === undefined ? {} : { sign_in_notice_cause: cause }),
  };
};

function parseReadinessEvidence(raw: unknown, label: string) {
  const x = object(raw, label);
  const listingAt = optionalText(x.last_listing_at, 'last_listing_at');
  const replyAt = optionalText(x.last_reply_at, 'last_reply_at');
  for (const value of [listingAt, replyAt]) {
    if (value !== undefined && Number.isNaN(Date.parse(value))) throw new Error(`Malformed provider topology ${label} time.`);
  }
  return {
    credential: oneOf(x.credential, credentialEvidenceValues, 'readiness credential'),
    ...(listingAt === undefined ? {} : { last_listing_at: listingAt }),
    ...optionalField(x, 'last_listing_ok', optionalBool),
    ...optionalField(x, 'last_listing_model_count', optionalInteger),
    ...(replyAt === undefined ? {} : { last_reply_at: replyAt }),
    ...optionalField(x, 'last_reply_ok', optionalBool),
  };
}

export function parseProviderTopology(value: unknown): ProviderTopologyPayload {
  const root = object(value, 'reply');
  if (text(root.schema_version, 'schema_version') !== PROVIDER_TOPOLOGY_SCHEMA) throw new Error('Malformed provider topology schema version.');
  const parseVendors = list(root.vendors, 'vendors').map((raw, i) => { const x = object(raw, `vendors[${i}]`); return { vendor_id: text(x.vendor_id, 'vendor_id'), label: text(x.label, 'label'), enabled: bool(x.enabled, 'enabled') }; });
  const parseAccounts = list(root.accounts, 'accounts').map((raw, i) => {
    const x = object(raw, `accounts[${i}]`);
    const plan = x.plan_credit_plan === undefined || x.plan_credit_plan === null ? undefined : oneOf(x.plan_credit_plan, planCreditPlans, 'plan_credit_plan');
    const billingDay = optionalInteger(x.plan_credit_billing_day, 'plan_credit_billing_day');
    if (billingDay !== undefined && (billingDay < 1 || billingDay > 31)) throw new Error('Malformed provider topology plan_credit_billing_day.');
    const planCredit = x.plan_credit === undefined || x.plan_credit === null ? undefined : parsePlanCreditProjection(x.plan_credit, `accounts[${i}].plan_credit`);
    return { account_id: text(x.account_id, 'account_id'), vendor_id: text(x.vendor_id, 'vendor_id'), label: text(x.label, 'label'), purpose: text(x.purpose, 'purpose'), enabled: bool(x.enabled, 'enabled'),
      ...(x.image_generation === true ? { image_generation: true } : {}),
      ...(plan === undefined ? {} : { plan_credit_plan: plan }),
      ...(billingDay === undefined ? {} : { plan_credit_billing_day: billingDay }),
      ...optionalField(x, 'plan_credit_custom_amount', optionalText),
      ...(planCredit === undefined ? {} : { plan_credit: planCredit }) };
  });
  const parseLanes = list(root.billing_lanes, 'billing_lanes').map((raw, i) => { const x = object(raw, `billing_lanes[${i}]`); return { billing_lane_id: text(x.billing_lane_id, 'billing_lane_id'), label: text(x.label, 'label'), intended_class: text(x.intended_class, 'intended_class') }; });
  const parseCredentials = list(root.credentials, 'credentials').map((raw, i) => { const x = object(raw, `credentials[${i}]`); const sourceClass = x.source_class === undefined || x.source_class === null ? undefined : oneOf(x.source_class, sourceClasses, 'source_class'); return { credential_reference_id: text(x.credential_reference_id, 'credential_reference_id'), account_id: text(x.account_id, 'account_id'), source_id: text(x.source_id, 'source_id'), enabled: bool(x.enabled, 'enabled'), ...(sourceClass === undefined ? {} : { source_class: sourceClass }), ...optionalField(x, 'source_kind', optionalText), ...optionalField(x, 'environment_name', optionalText), ...optionalField(x, 'sign_in_location', optionalText), ...parseSignIn(x) }; });
  const parseRoutes = list(root.routes, 'routes').map((raw, i) => { const x = object(raw, `routes[${i}]`); return { route_instance_id: text(x.route_instance_id, 'route_instance_id'), account_id: text(x.account_id, 'account_id'), route_type_id: text(x.route_type_id, 'route_type_id'), credential_reference_id: text(x.credential_reference_id, 'credential_reference_id'), label: text(x.label, 'label'), enabled: bool(x.enabled, 'enabled'), generation: integer(x.generation, 'generation'), ...optionalField(x, 'billing_lane_id', optionalText), execution_modes: x.execution_modes === undefined ? [] : list(x.execution_modes, 'execution_modes').map((mode) => oneOf(mode, executionModes, 'execution_mode')), availability: x.availability === undefined ? 'pending' as const : oneOf(x.availability, ['active', 'unavailable', 'disabled', 'pending'] as const, 'availability'), ...optionalField(x, 'unavailable_cause', optionalText), ...optionalField(x, 'unavailable_message', optionalText), ...optionalField(x, 'unavailable_at', optionalText), readiness: oneOf(x.readiness, readinessValues, 'readiness'), evidence: parseReadinessEvidence(x.evidence, `routes[${i}].evidence`), ...optionalField(x, 'cause', optionalText), ...compatField(x.compat) }; });
  const parseBindings = list(root.bindings, 'bindings').map((raw, i) => { const x = object(raw, `bindings[${i}]`); return { model_binding_id: text(x.model_binding_id, 'model_binding_id'), route_instance_id: text(x.route_instance_id, 'route_instance_id'), account_id: text(x.account_id, 'account_id'), route_type_id: text(x.route_type_id, 'route_type_id'), route_generation: integer(x.route_generation, 'route_generation'), vendor_model_id: text(x.vendor_model_id, 'vendor_model_id'), execution_mode: oneOf(x.execution_mode, executionModes, 'execution_mode'), billing_lane_id: text(x.billing_lane_id, 'billing_lane_id'), label: text(x.label, 'label'), enabled: bool(x.enabled, 'enabled'), status: oneOf(x.status, bindingStatuses, 'status'), ...(optionalText(x.hold_cause, 'hold_cause') === undefined ? {} : { hold_cause: optionalText(x.hold_cause, 'hold_cause') }), ...optionalField(x, 'credential_reference_id', optionalText), ...optionalField(x, 'credential_generation', optionalInteger), ...optionalField(x, 'resolver_revision', optionalInteger), ...optionalField(x, 'source_revision', optionalInteger), ...optionalField(x, 'reference_revision', optionalInteger), ...optionalField(x, 'grant_revision', optionalInteger), ...optionalField(x, 'pin_id', optionalText), ...optionalField(x, 'pin_revision', optionalInteger), ...optionalField(x, 'subject_namespace', optionalText) }; });
  const parseHome = (raw: unknown, label: string) => parseNativeHome(raw, `provider topology ${label}`, true);
  const parseRuntime = list(root.runtime_bindings, 'runtime_bindings').map((raw, i) => { const x = object(raw, `runtime_bindings[${i}]`); const expiry = optionalText(x.credential_expires_at, 'credential_expires_at'); if (expiry !== undefined && Number.isNaN(Date.parse(expiry))) throw new Error('Malformed provider topology credential_expires_at.'); return { model_binding_id: text(x.model_binding_id, 'model_binding_id'), account_id: text(x.account_id, 'account_id'), route_instance_id: text(x.route_instance_id, 'route_instance_id'), route_type_id: text(x.route_type_id, 'route_type_id'), route_generation: integer(x.route_generation, 'route_generation'), vendor_model_id: text(x.vendor_model_id, 'vendor_model_id'), execution_mode: oneOf(x.execution_mode, executionModes, 'execution_mode'), vendor_id: text(x.vendor_id, 'vendor_id'), account_label: text(x.account_label, 'account_label'), billing_lane_id: text(x.billing_lane_id, 'billing_lane_id'), intended_class: text(x.intended_class, 'intended_class'), configured_auth_source: text(x.configured_auth_source, 'configured_auth_source'), credential_reference_id: text(x.credential_reference_id, 'credential_reference_id'), credential_generation: integer(x.credential_generation, 'credential_generation'), pin_id: text(x.pin_id, 'pin_id'), pin_revision: integer(x.pin_revision, 'pin_revision'), expected_auth_class: text(x.expected_auth_class, 'expected_auth_class'), native_home: parseHome(x.native_home, `runtime_bindings[${i}].native_home`), ...(expiry === undefined ? {} : { credential_expires_at: expiry }) }; });
  const parseResources = list(root.resources, 'resources').map((raw, i) => { const x = object(raw, `resources[${i}]`); return { route_instance_id: text(x.route_instance_id, 'route_instance_id'), generation: integer(x.generation, 'generation'), ...optionalField(x, 'credential_generation', optionalInteger), status: text(x.status, 'status'), active: bool(x.active, 'active'), candidate_pins: integer(x.candidate_pins, 'candidate_pins'), lease_count: integer(x.lease_count, 'lease_count'), retirement_failed: bool(x.retirement_failed, 'retirement_failed') }; });
  const parseHolds = list(root.holds, 'holds').map((raw, i) => { const x = object(raw, `holds[${i}]`); return { target_id: text(x.target_id, 'target_id'), cause: text(x.cause, 'cause') }; });
  return { schema_version: PROVIDER_TOPOLOGY_SCHEMA, config_revision: integer(root.config_revision, 'config_revision'), runtime_revision: integer(root.runtime_revision, 'runtime_revision'), runtime_state: oneOf(root.runtime_state, states, 'runtime_state'), vendors: parseVendors, accounts: parseAccounts, billing_lanes: parseLanes, credentials: parseCredentials, routes: parseRoutes, bindings: parseBindings, runtime_bindings: parseRuntime, resources: parseResources, holds: parseHolds };
}

function optionalField<T>(value: JsonObject, key: string, parse: (item: unknown, label: string) => T | undefined): Record<string, T> {
  const parsed = parse(value[key], key);
  return parsed === undefined ? {} : { [key]: parsed };
}

export interface ProviderAdminClient { readProviderTopology(): Promise<ProviderTopologyPayload> }
export function providerAdminRequests(request: Request): ProviderAdminClient {
  return { async readProviderTopology() { return parseProviderTopology(await request('query', PROVIDER_TOPOLOGY_SCHEMA, {}, [PROVIDER_TOPOLOGY_SCHEMA], 10_000)); } };
}
