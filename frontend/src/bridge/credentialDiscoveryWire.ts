/**
 * Wire shape for contracts/catalog/credential-discovery.v1.md.
 * The machine-fact read: the host reports what this machine already has, so no
 * surface asks the user for an env var name, a server address, or an exe path.
 * Presence only - no credential value ever appears in a row.
 * Mirrors internal/seam/credential_discovery.go.
 */
import { Schema } from './schemaNames';

export const CREDENTIAL_DISCOVERY = Schema.CredentialDiscovery;

export type CredentialSourceProvider = 'anthropic' | 'openai' | 'gemini' | 'ollama' | 'codex';

/**
 * The three 2026-09-22 additive rows (node-executable, npm-executable,
 * claude-executable) are MACHINE FACTS, never credentials: 'found' means "this
 * program is on this machine", not "a credential exists". Nothing enrolls one,
 * nothing bills against one, and gormlin.source-models.v1 refuses one with
 * 'unsupported'. They exist so the Claude subscription route can offer an
 * install and a sign-in it has actually observed the means for, instead of
 * asking the operator whether they have Node.
 */
export type CredentialSourceKind =
  | 'env'
  | 'claude-signin-file'
  | 'ollama-local'
  | 'ollama-signed-in'
  | 'codex-executable'
  | 'node-executable'
  | 'npm-executable'
  | 'claude-executable';

/** The prerequisite programs of the Claude subscription lane, in the order the host reports them. */
export const PREREQUISITE_KINDS: readonly CredentialSourceKind[] =
  ['node-executable', 'npm-executable', 'claude-executable'];

/** What this read observed. 'found' is never reported for an unobserved candidate. */
export type CredentialSourceState = 'found' | 'absent' | 'unreachable' | 'not-checked';

/** Closed cause vocabulary; always present on 'unreachable' and 'not-checked'. */
export type CredentialDiscoveryCause =
  | 'endpoint-unreachable'
  | 'observation-unavailable'
  | 'path-search-not-authorized';

/**
 * Where a row's resolved absolute executable path came from. Present only on a
 * row whose endpoint is such a path. 'user-picked' is a path the host resolved
 * from the native OS file picker it opened; a page never names a path, so no
 * value here can originate in a page.
 */
export type CredentialSourceProvenance =
  | 'known-location'
  | 'configured-route'
  | 'user-picked';

export const CREDENTIAL_SOURCE_PROVENANCES: readonly CredentialSourceProvenance[] =
  ['known-location', 'configured-route', 'user-picked'];

/** The page names nothing: the host owns the candidate table. */
export type CredentialDiscoveryRequest = Record<string, never>;

/** One candidate row. source_id is the only handle a later command may name. */
export interface DiscoveredCredentialSource {
  readonly source_id: string;
  readonly provider: CredentialSourceProvider;
  readonly kind: CredentialSourceKind;
  /** Consumer-facing, e.g. 'ANTHROPIC_API_KEY'. */
  readonly label: string;
  readonly state: CredentialSourceState;
  readonly env_name?: string;
  readonly endpoint?: string;
  /** Host-observed installation locator; endpoint remains the resolved executable. */
  readonly installation_path?: string;
  readonly cause_type?: CredentialDiscoveryCause;
  readonly provenance?: CredentialSourceProvenance;
}

/** A fresh bounded observation: no revision, no receipt, expires with observed_at. */
export interface CredentialDiscoveryReply {
  readonly schema_version: typeof CREDENTIAL_DISCOVERY;
  readonly observed_at: string;
  readonly sources: readonly DiscoveredCredentialSource[];
}
