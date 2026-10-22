export const ONBOARDING_LOCAL = 'gormlin.onboarding.local-models.v1' as const;
export interface LocalModel {
  readonly id: string;
  readonly digest: string;
  readonly remote_model?: string;
  readonly remote_host?: string;
}
export interface LocalModelOperation {
  readonly operation_id: string;
  readonly kind?: 'pull' | 'embedding_setup';
  readonly stage?: string;
  readonly model_binding_id?: string;
  readonly model: string;
  readonly status: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';
  readonly completed: number;
  readonly total: number;
  readonly digest?: string;
  readonly cause: string;
  readonly config_revision: number;
  readonly endpoint: string;
  readonly observed_at: string;
}
export interface LocalModelSetupState {
  readonly platform: 'darwin' | 'windows' | 'linux' | 'unsupported';
  readonly endpoint_scope: 'local' | 'external' | 'unknown';
  readonly install_state: 'installed' | 'missing' | 'unknown' | 'not_applicable' | 'unsupported';
  readonly daemon_state: 'reachable' | 'unreachable' | 'unknown';
  readonly embedding_state: 'present' | 'missing' | 'unknown';
  readonly configured_model: string;
  readonly digest?: string;
  readonly cause?: string;
  readonly minimum_os?: string;
  readonly install_available: boolean;
  readonly install_effects: readonly string[];
}
export interface LocalModelsReply {
  readonly schema_version: typeof ONBOARDING_LOCAL;
  readonly model_binding_id?: string;
  readonly config_revision: number;
  readonly endpoint: string;
  readonly models: readonly LocalModel[];
  readonly inventory_observed: boolean;
  readonly inventory_error?: string;
  readonly operation_error?: string;
  readonly observed_at?: string;
  readonly operation?: LocalModelOperation;
  readonly setup_state?: LocalModelSetupState;
}
export interface LocalPullRequest {
  readonly action: 'pull';
  readonly model_binding_id?: string;
  readonly command_id: string;
  readonly expected_revision: number;
  readonly model: string;
}
export interface LocalEmbeddingSetupRequest {
  readonly action: 'install_and_pull_embedding';
  readonly command_id: string;
}
