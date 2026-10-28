import { PROVIDER_ENROLL, type ProviderEnrollment, type ProviderEnrollmentReceipt, type ProviderEnrollmentReply } from './providerEnrollmentWire';
import { parseProviderTopology } from './providerAdminRequests';
import { publishProviderModelInvalidation } from './providerModelInvalidationEvents';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const encoder = new TextEncoder();
const object = (v: unknown): Record<string, unknown> | null =>
  v !== null && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : null;
export const enrollmentText = (v: unknown, limit = 256): v is string => typeof v === 'string' && v.length > 0 && v.trim() === v
  && encoder.encode(v).length <= limit && !/[\u0000-\u001f\u007f-\u009f]/u.test(v);
const textFields = ['command_id', 'account_id', 'account_label', 'account_purpose', 'billing_lane_id', 'billing_lane_label',
  'route_instance_id', 'route_label', 'credential_source_id', 'credential_reference_id', 'model_binding_id', 'vendor_model_id', 'binding_label'] as const;
const fields = [...textFields, 'expected_revision', 'route_type_id', 'execution_mode', 'native_executable', 'native_installation_path', 'base_url', 'environment_name', 'local_only'];

export function validNativeExecutable(value: unknown): value is string {
  return enrollmentText(value, 2048) && /^(?:[A-Za-z]:[\\/]|\\\\|\/)/.test(value) && !/[{}%$]/.test(value);
}

export function validEnrollment(v: unknown): v is ProviderEnrollment {
  const x = object(v);
  if (!x || Object.keys(x).some((key) => !fields.includes(key as typeof fields[number]))
    || !textFields.every((key) => enrollmentText(x[key])) || !Number.isSafeInteger(x.expected_revision) || Number(x.expected_revision) < 1
    || !enrollmentText(x.base_url, 2048) || encoder.encode(JSON.stringify(x)).length > 16384) return false;
  return (x.execution_mode === undefined || x.execution_mode === 'ordinary' || x.execution_mode === 'native_agent') && validEnrollmentSource(x);
}

export function validEnrollmentSource(x: { readonly route_type_id?: unknown; readonly base_url?: unknown;
  readonly environment_name?: unknown; readonly local_only?: unknown; readonly execution_mode?: unknown; readonly native_executable?: unknown;
  readonly native_installation_path?: unknown }): boolean {
  if (!enrollmentText(x.base_url, 2048)) return false;
  if (x.native_executable !== undefined && x.native_executable !== ''
    && (x.route_type_id !== 'openai.subscription.app-server' || !validNativeExecutable(x.native_executable))) return false;
  if (x.native_installation_path !== undefined && x.native_installation_path !== ''
    && (x.route_type_id !== 'openai.subscription.app-server' || !validNativeExecutable(x.native_installation_path))) return false;
  // Do not retain a pasted key, auth URL, or a source other than the named policy.
  if (x.route_type_id === 'ollama.local.proxy' || x.route_type_id === 'ollama.subscription.local-relay') {
    const relay = x.route_type_id === 'ollama.subscription.local-relay';
    if (relay && x.local_only !== false) return false;
    if (!relay && x.local_only !== true) return false;
    if (x.environment_name !== '') return false;
    if (!/^http:\/\/(?:localhost|127\.0\.0\.1|\[::1\])(?::[0-9]+)?\/?$/i.test(x.base_url)) return false;
    try {
      const url = new URL(x.base_url);
      const host = url.hostname.toLowerCase();
      if (url.protocol !== 'http:' || !['localhost', '127.0.0.1', '[::1]', '::1'].includes(host)
        || url.username !== '' || url.password !== '' || (url.pathname !== '' && url.pathname !== '/')
        || url.search !== '' || url.hash !== '' || (url.port !== '' && (!/^\d+$/.test(url.port)
          || Number(url.port) < 1 || Number(url.port) > 65535))) return false;
    } catch { return false; }
  } else {
    // The Claude subscription route accepts either source policy: a blank name
    // keeps the Claude CLI credential file, and a valid name selects the
    // long-lived subscription token held in exactly that variable. Codex names
    // no variable at all; every other route here requires one.
    const named = typeof x.environment_name === 'string' && x.environment_name !== '';
    const validName = named && enrollmentText(x.environment_name) && /^[A-Za-z_][A-Za-z0-9_]*$/.test(x.environment_name as string);
    const noEnv = x.route_type_id === 'openai.subscription.app-server';
    const optionalEnv = x.route_type_id === 'anthropic.subscription.messages';
    if (x.local_only !== false || typeof x.environment_name !== 'string') return false;
    if (noEnv ? named : optionalEnv ? (named && !validName) : !validName) return false;
    if (noEnv && x.execution_mode !== 'native_agent') return false;
    const ordinaryOnly = ['anthropic.subscription.messages', 'anthropic.api.messages', 'openai.api.http'];
    if (ordinaryOnly.includes(String(x.route_type_id)) && x.execution_mode !== undefined && x.execution_mode !== 'ordinary') return false;
    const origin = x.route_type_id === 'gemini.api.generate-content' ? 'https://generativelanguage.googleapis.com'
      : x.route_type_id === 'ollama.subscription.cloud-http' ? 'https://ollama.com'
      : x.route_type_id === 'anthropic.subscription.messages' || x.route_type_id === 'anthropic.api.messages' ? 'https://api.anthropic.com'
      : x.route_type_id === 'openai.api.http' ? 'https://api.openai.com'
      : x.route_type_id === 'openai.subscription.app-server' ? 'https://api.openai.com/v1' : null;
    if (!origin || (x.base_url !== origin && x.base_url !== `${origin}/`)) return false;
  }
  return true;
}

export function enrollmentReceipt(value: unknown, request: ProviderEnrollment): ProviderEnrollmentReceipt | null {
  const x = object(value);
  if (!x || !Number.isSafeInteger(x.resulting_revision) || Number(x.resulting_revision) < 1
    || !(['command_id', 'account_id', 'route_instance_id', 'model_binding_id', 'credential_reference_id'] as const).every((key) => x[key] === request[key])) return null;
  return { command_id: request.command_id, account_id: request.account_id, route_instance_id: request.route_instance_id,
    model_binding_id: request.model_binding_id, credential_reference_id: request.credential_reference_id,
    receipt_id: typeof x.receipt_id === 'string' ? x.receipt_id : '', resulting_revision: Number(x.resulting_revision) };
}

export function providerEnrollmentRequests(request: Request) {
  return {
    async enrollProvider(command: ProviderEnrollment): Promise<ProviderEnrollmentReply> {
      if (!validEnrollment(command)) throw new Error('Enrollment fields or source policy are invalid. No enrollment was sent.');
      const raw = object(await request('command', PROVIDER_ENROLL, { ...command }, [PROVIDER_ENROLL], 130_000));
      const receipt = enrollmentReceipt(raw, command);
      if (!raw || raw.schema_version !== PROVIDER_ENROLL || !receipt) {
        throw new Error('The enrollment receipt could not be verified. Retain this exact request for retry.');
      }
      const reply: ProviderEnrollmentReply = { schema_version: PROVIDER_ENROLL, ...receipt, topology: parseProviderTopology(raw.topology) };
      publishProviderModelInvalidation({ cause: 'account_added', accountId: reply.account_id,
        configurationRevision: reply.resulting_revision });
      return reply;
    },
  };
}
