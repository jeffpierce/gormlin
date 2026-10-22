import type { PalaceMemorySummary } from './palaceWire';
import type { PalaceEmbeddingProfile } from './palaceSemanticWire';
import { Schema } from './schemaNames';

// palaceRecallWire.ts — the page shape contracts/catalog/palace-recall.v1.md
// returns, mirrored from internal/seam/palace_recall.go field for field so the
// Admin surface reads one vocabulary rather than a second one.
//
// Bounds here are the same numbers that file states, because the host refuses
// on them: the page must never be the only place they exist.

export const PALACE_RECALL_QUERY = Schema.PalaceRecallQuery;
export const PALACE_RECALL_DEADLINE_MS = 610_000;

export const PALACE_RECALL_MAX_QUERY_BYTES = 4096;
export const PALACE_RECALL_DEFAULT_LIMIT = 20;
export const PALACE_RECALL_MIN_LIMIT = 1;
export const PALACE_RECALL_MAX_LIMIT = 100;
export const PALACE_RECALL_MAX_DATABASES = 16;

export type PalaceRecallArchive = 'active' | 'archived' | 'all';
export type PalaceRecallAction = 'single' | 'many';

export const PALACE_RECALL_SCOPE_SINGLE = 'database_local_single_call';
export const PALACE_RECALL_SCOPE_MULTI = 'database_global_multi_call';

/** Gate reason codes, accepted and rejected. An empty page with one of the
 * rejected codes is a successful no-answer outcome, never an error. */
export type PalaceRecallGateReason =
  | 'passed_exact_anchor'
  | 'passed_dense_floor'
  | 'passed_bm25f_floor'
  | 'rejected_all_arms_weak'
  | 'rejected_ambiguous'
  | 'rejected_empty'
  | '';

export interface PalaceRecallGeneration {
  readonly database: string; readonly sequence: number; readonly digest: string;
}

export interface PalaceRecallEvidence {
  readonly bm25f_score?: number; readonly bm25f_matched_fields?: readonly string[];
  readonly dense_raw_cosine?: number; readonly dense_cohort?: string; readonly anchor_kind?: string;
}

export interface PalaceRecallDegradation { readonly mode: string; readonly arms: readonly string[] }

export interface PalaceRecallItem {
  readonly memory: PalaceMemorySummary; readonly database: string; readonly score: number;
  readonly rank: number; readonly scope: string; readonly scope_warning: string;
  readonly gate_reason_code: PalaceRecallGateReason; readonly evidence?: PalaceRecallEvidence;
}

export interface PalaceRecallPage {
  readonly scope: string; readonly scope_warning: string; readonly results: readonly PalaceRecallItem[];
  readonly count: number; readonly search_method: string; readonly gate_reason_code: PalaceRecallGateReason;
  readonly authority_intent: string; readonly degradation: PalaceRecallDegradation | null;
  readonly profile: PalaceEmbeddingProfile; readonly generations: readonly PalaceRecallGeneration[];
  readonly observed_at: string;
}

export interface PalaceRecallSingleQuery {
  readonly database: string; readonly query: string;
  readonly archive?: PalaceRecallArchive; readonly limit?: number;
}

export interface PalaceRecallManyQuery {
  readonly databases: readonly string[]; readonly query: string;
  readonly archive?: PalaceRecallArchive; readonly limit?: number;
}
