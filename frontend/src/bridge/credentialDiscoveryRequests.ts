/**
 * Page side of contracts/catalog/credential-discovery.v1.md.
 * One read, no request fields: the host owns the candidate table, so nothing
 * here names an environment variable, a file path, or an endpoint. Each row is
 * one glyph+word state the caller renders on the thing itself.
 */
import {
  CREDENTIAL_DISCOVERY,
  CREDENTIAL_SOURCE_PROVENANCES,
  type CredentialDiscoveryCause,
  type CredentialDiscoveryReply,
  type CredentialSourceKind,
  type CredentialSourceProvenance,
  type CredentialSourceProvider,
  type CredentialSourceState,
  type DiscoveredCredentialSource,
} from './credentialDiscoveryWire';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

const PROVIDERS: readonly CredentialSourceProvider[] = ['anthropic', 'openai', 'gemini', 'ollama', 'codex'];
// The three prerequisite-executable kinds are the additive 2026-09-22 rows of
// the contract; they arrive last and are ordinary rows in every other respect.
const KINDS: readonly CredentialSourceKind[] = ['env', 'claude-signin-file', 'ollama-local', 'ollama-signed-in',
  'codex-executable', 'node-executable', 'npm-executable', 'claude-executable'];
const STATES: readonly CredentialSourceState[] = ['found', 'absent', 'unreachable', 'not-checked'];
const CAUSES: readonly CredentialDiscoveryCause[] = ['endpoint-unreachable', 'observation-unavailable', 'path-search-not-authorized'];

const invalid = (): never => { throw new Error('The host returned an incomplete credential discovery observation. Read it again.'); };
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid();
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length > 0 && value.length <= max ? value : invalid();
const optionalText = (value: unknown, max = 2048): string | undefined => value === undefined || value === '' ? undefined : text(value, max);
const date = (value: unknown): string => { const result = text(value, 64); return Number.isNaN(Date.parse(result)) ? invalid() : result; };

function parseSource(value: unknown): DiscoveredCredentialSource {
  const row = object(value);
  const provider = row.provider as CredentialSourceProvider;
  const kind = row.kind as CredentialSourceKind;
  const state = row.state as CredentialSourceState;
  if (!PROVIDERS.includes(provider) || !KINDS.includes(kind) || !STATES.includes(state)) return invalid();
  const cause = row.cause_type === undefined ? undefined : row.cause_type as CredentialDiscoveryCause;
  if (cause !== undefined && !CAUSES.includes(cause)) return invalid();
  // Every unreachable or not-checked row carries a cause; found and absent carry none.
  if ((state === 'unreachable' || state === 'not-checked') !== (cause !== undefined)) return invalid();
  const env_name = optionalText(row.env_name, 256);
  if (kind === 'env' && env_name === undefined) return invalid();
  const endpoint = optionalText(row.endpoint);
  const installationPath = optionalText(row.installation_path);
  // Provenance says where a resolved absolute path came from, so it is only
  // meaningful beside one. The page never supplies or reconstructs a path.
  const provenance = row.provenance === undefined ? undefined : row.provenance as CredentialSourceProvenance;
  if (provenance !== undefined && (!CREDENTIAL_SOURCE_PROVENANCES.includes(provenance) || endpoint === undefined)) return invalid();
  if (installationPath !== undefined && (row.kind !== 'codex-executable' || endpoint === undefined || state !== 'found')) return invalid();
  return { source_id: text(row.source_id, 256), provider, kind, label: text(row.label, 256), state,
    ...(env_name === undefined ? {} : { env_name }),
    ...(endpoint === undefined ? {} : { endpoint }),
    ...(installationPath === undefined ? {} : { installation_path: installationPath }),
    ...(cause === undefined ? {} : { cause_type: cause }),
    ...(provenance === undefined ? {} : { provenance }) };
}

function parse(value: unknown): CredentialDiscoveryReply {
  const reply = object(value);
  if (reply.schema_version !== CREDENTIAL_DISCOVERY || !Array.isArray(reply.sources) || reply.sources.length > 64) return invalid();
  const sources = reply.sources.map(parseSource);
  const ids = new Set(sources.map((source) => source.source_id));
  if (ids.size !== sources.length) return invalid();
  return { schema_version: CREDENTIAL_DISCOVERY, observed_at: date(reply.observed_at), sources };
}

export function credentialDiscoveryRequests(request: Request) {
  return {
    /** Read what this machine already has. Rows expire with observed_at; a stale row is authority for nothing. */
    async readCredentialDiscovery(): Promise<CredentialDiscoveryReply> {
      return parse(await request('query', CREDENTIAL_DISCOVERY, {}, [CREDENTIAL_DISCOVERY], 15_000));
    },
  };
}
