import type { JobOutputCoverage } from './jobsWire';

export const RUN_ARTIFACTS_QUERY = 'gormlin.run_artifacts.query.v1';
export const RUN_ARTIFACTS_OPEN = 'gormlin.run_artifacts.open.v1';

export interface RunArtifactsQuery { readonly run_id: string; readonly snapshot_id?: string; readonly cursor?: string }
export interface RunArtifactSourceRef {
  readonly source_id: string; readonly source_kind: string; readonly publication_id?: string;
  readonly task_id?: string; readonly attempt_id?: string; readonly revision?: number; readonly observed_at?: string;
}
export interface RunArtifactAction {
  readonly kind: 'open' | 'diff'; readonly source_id: string; readonly version_id?: string;
  readonly proposal_id?: string; readonly location_id?: string; readonly revision?: number;
  readonly digest?: string; readonly path?: string;
}
export interface RunArtifactFile {
  readonly artifact_id: string; readonly group: 'uncommitted' | 'committed' | 'outside' | 'evidence';
  readonly kind: 'code' | 'document' | 'log'; readonly location_id: string; readonly repository?: string;
  readonly display_path?: string;
  readonly path: string; readonly state: 'uncommitted' | 'committed' | 'outside_by_design' | 'command_exit' | 'retained' | 'absent';
  readonly agent_name?: string; readonly short_commit?: string; readonly exit_code?: number;
  readonly version_id?: string; readonly action?: RunArtifactAction; readonly sources: readonly RunArtifactSourceRef[];
}
export interface RunArtifactResource {
  readonly resource_id: string; readonly kind: string; readonly label: string;
  readonly coverage?: JobOutputCoverage; readonly sources: readonly RunArtifactSourceRef[];
}
export interface RunArtifactIssue { readonly source: string; readonly identity?: string; readonly code: string }
export interface RunArtifactsReply {
  readonly run_id: string; readonly snapshot_id: string; readonly catalog_revision: number; readonly observed_at: string;
  readonly file_count?: number; readonly uncommitted_count?: number; readonly resource_count?: number;
  readonly source_set_id?: string; readonly source_set_digest?: string;
  readonly files: readonly RunArtifactFile[]; readonly resources: readonly RunArtifactResource[];
  readonly open_receipts: readonly RunArtifactsOpenReceipt[];
  readonly issues: readonly RunArtifactIssue[]; readonly has_more: boolean; readonly next_cursor?: string;
}
export interface RunArtifactsOpenCommand {
  readonly command_id: string; readonly run_id: string; readonly snapshot_id: string;
  readonly artifact_id: string; readonly source_id: string; readonly action: 'open' | 'diff';
  readonly version_id?: string; readonly location_id?: string;
}
export interface RunArtifactsOpenReceipt {
  readonly command_id: string; readonly run_id: string; readonly artifact_id: string; readonly source_id: string;
  readonly location_id?: string; readonly effect: '' | 'editor_launched' | 'review_diff_loaded' | 'external_effect_unconfirmed'; readonly state: 'launched' | 'loaded' | 'failed' | 'uncertain';
  readonly proposal_id?: string; readonly revision?: number; readonly digest?: string;
  readonly path?: string; readonly error_code?: string;
  readonly replayed?: boolean;
}
export interface RunArtifactsClient {
  queryRunArtifacts(query: RunArtifactsQuery): Promise<RunArtifactsReply>;
  openRunArtifact(command: RunArtifactsOpenCommand): Promise<RunArtifactsOpenReceipt>;
}
