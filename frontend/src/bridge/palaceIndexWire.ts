import type { PalaceEmbeddingProfile } from './palaceSemanticWire';

export const PALACE_INDEX_START = 'gormlin.palace.index.start.v1';
export const PALACE_INDEX_STATUS = 'gormlin.palace.index.status.v1';
export const PALACE_INDEX_CONTROL = 'gormlin.palace.index.control.v1';
export const PALACE_INDEX_PAGE_SIZE = 20;
export const PALACE_INDEX_DEADLINE_MS = 610_000;

export type PalaceIndexArchive = 'active' | 'archived' | 'all';
export type PalaceIndexMode = 'missing' | 'repair' | 'all';
export type PalaceIndexState = 'queued' | 'running' | 'stopping' | 'stopped' | 'interrupted' | 'completed' | 'completed_errors';
export type PalaceIndexAction = 'stop' | 'resume';

export interface PalaceIndexStart {
  readonly command_id: string;
  readonly database: string;
  readonly archive: PalaceIndexArchive;
  readonly mode: PalaceIndexMode;
}

export interface PalaceIndexQuery {
  readonly database: string;
  readonly run_id?: string;
  readonly issue_offset?: number;
}

export interface PalaceIndexControl {
  readonly command_id: string;
  readonly database: string;
  readonly run_id: string;
  readonly expected_attempt: number;
  readonly action: PalaceIndexAction;
}

export interface PalaceIndexIssue {
  readonly memory_id: number;
  readonly state: string;
  readonly code: string;
  readonly message: string;
}

export interface PalaceIndexRun {
  readonly run_id: string;
  readonly database: string;
  readonly revision: number;
  readonly attempt: number;
  readonly state: PalaceIndexState;
  readonly mode: PalaceIndexMode;
  readonly archive: PalaceIndexArchive;
  readonly profile: PalaceEmbeddingProfile;
  readonly created_at: string;
  readonly updated_at: string;
  readonly total: number;
  readonly pending: number;
  readonly succeeded: number;
  readonly failed: number;
  readonly stale: number;
  readonly current_memory_id?: number;
  readonly last_error: string;
  readonly issue_total: number;
  readonly issue_offset: number;
  readonly issues: readonly PalaceIndexIssue[];
}

export interface PalaceIndexStatus {
  readonly database: string;
  readonly run: PalaceIndexRun | null;
}

export interface PalaceIndexClient {
  readonly palaceIndexStart: (payload: PalaceIndexStart) => Promise<PalaceIndexRun>;
  readonly palaceIndexStatus: (payload: PalaceIndexQuery) => Promise<PalaceIndexStatus>;
  readonly palaceIndexControl: (payload: PalaceIndexControl) => Promise<PalaceIndexRun>;
}
