/**
 * Wire shape for contracts/catalog/source-models.v1.md.
 * Lists a provider's models for a credential the machine already has, so models
 * are picked and never typed. The host resolves the credential itself; no
 * credential value appears in the request or the reply.
 * Mirrors internal/seam/source_models.go.
 */
import { Schema } from './schemaNames';
import type { CredentialSourceProvider, CredentialSourceKind } from './credentialDiscoveryWire';
import type { DiscoveredModel } from './providerModelsWire';

export const SOURCE_MODELS = Schema.SourceModels;

/** Always set when inventory_observed is false; never set when it is true. */
export type SourceModelsCause =
  | 'credential-absent'
  | 'credential-unreadable'
  | 'credential-rejected'
  | 'provider-unavailable'
  | 'inventory-invalid'
  | 'unsupported';

/** Coordinates copied from one gormlin.credential-discovery.v1 row, nothing else. */
export interface DiscoveredSourceModelsRequest {
  readonly command_id: string;
  readonly source_id: string;
  readonly provider: CredentialSourceProvider;
  readonly kind: CredentialSourceKind;
  readonly env_name?: string;
  readonly endpoint?: string;
}

/** Read inventory for one already-enrolled account. Never combine with discovery coordinates. */
export interface AccountSourceModelsRequest {
  readonly command_id: string;
  readonly account_id: string;
  /** Required when this account has several enabled routes. */
  readonly route_instance_id?: string;
  /** Bypass retained inventory only for an explicit operator refresh. */
  readonly force?: boolean;
}

export type SourceModelsRequest = DiscoveredSourceModelsRequest | AccountSourceModelsRequest;

/**
 * Secret-free. inventory_observed true with an empty models list is an observed
 * empty inventory. Failed account listings may omit runtime credential
 * generation when no lease was acquired; observation_id is present only when
 * a route-discovery attempt was admitted and persisted. A returned model is a
 * candidate to pick: not a verified credential, not a selection, not a binding.
 */
export interface SourceModelsReply {
  readonly schema_version: typeof SOURCE_MODELS;
  readonly command_id: string;
  readonly source_id: string;
  /** Present only for an enrolled-account request. */
  readonly account_id?: string;
  /** Route/config coordinates tie an account inventory to its exact observation. */
  readonly route_type_id?: string;
  readonly route_instance_id?: string;
  readonly route_generation?: number;
  readonly config_revision?: number;
  readonly credential_reference_id?: string;
  readonly credential_generation?: number;
  /** Durable route discovery observation for an enrolled-account inventory. */
  readonly observation_id?: string;
  readonly observed_at: string;
  readonly models: readonly DiscoveredModel[];
  readonly inventory_observed: boolean;
  readonly cause_type?: SourceModelsCause;
  /** Host's fixed cause token refining cause_type (e.g. provider_http_429). */
  readonly cause_detail?: string;
  /** `retained` means the host reused an inventory inside its minimum interval. */
  readonly served_from?: 'retained' | 'coalesced';
  /** Age of the reused inventory, in a compact duration such as `42s`. */
  readonly age?: string;
}
