/**
 * Wire shape for gormlin.native.file-pick.v1
 * (contracts/catalog/native-file-pick.v1.md), the "operator override" command
 * of contracts/catalog/provider-native-enrollment.v1.md's 2026-09-21 ruling
 * ("Known-location search and operator override"): known-location search
 * finds most installs, but the user can always point at a different
 * executable through the OS's own picker. The page never supplies, names or
 * echoes a path - the only way this device ever holds one is what this
 * reply's `path` carries, resolved and validated by the host itself.
 * Mirrors internal/bridge/route_native_filepick.go.
 */
import { Schema } from './schemaNames';
import type { RefusalCause } from './refusalCause';

export const NATIVE_FILE_PICK = Schema.NativeFilePick;

/** The closed, host-owned purpose vocabulary. A purpose decides the dialog's own title and file-type filter; the page supplies neither. */
export type FilePickPurpose = 'codex-executable';
export const FILE_PICK_PURPOSES: readonly FilePickPurpose[] = ['codex-executable'];

/** The page names an identity and a purpose - never a path. */
export interface FilePickRequest {
  readonly command_id: string;
  readonly purpose: FilePickPurpose;
}

/**
 * 'selected': the operator chose a file; the host resolved and validated it
 * and reports it as `path` with `provenance: 'user-picked'`. 'cancelled': the
 * operator dismissed the dialog without choosing - nothing changes, and this
 * is not a failure. 'failed': the picker itself could not be opened or
 * observed, or what was chosen could not be resolved; `cause_type` explains
 * why, from the closed refusal vocabulary of wire-contract.v1.md.
 */
export type FilePickStatus = 'selected' | 'cancelled' | 'failed';

/** `path`/`installation_path`/`provenance` present only on 'selected'; `cause_type` only on 'failed'. */
export interface FilePickReply {
  readonly schema_version: typeof NATIVE_FILE_PICK;
  readonly command_id: string;
  readonly purpose: FilePickPurpose;
  readonly status: FilePickStatus;
  readonly path?: string;
  /** Original host-observed locator, retained while path remains resolved for display. */
  readonly installation_path?: string;
  readonly provenance?: 'user-picked';
  readonly cause_type?: RefusalCause;
  readonly observed_at: string;
}
