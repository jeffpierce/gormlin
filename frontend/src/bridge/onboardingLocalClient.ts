import { OnboardingLocalModelsSchema } from './generated/onboardingLocal.gen';
import type { LocalModelCommand, LocalModelOperation, LocalModelQuery, LocalModelSnapshot } from './generated/onboardingLocal.gen';
import type { ClientRequest } from './clientRequests';

// Comparison-only facts from the specific prompt the user accepted. The host
// resolves the target independently and refuses if these facts have changed.
export interface OllamaSetupConsent {
  readonly setup_action: 'install' | 'start' | 'pull';
  readonly expected_config_revision: number;
  readonly expected_endpoint: string;
  readonly expected_model: string;
}

// Host-owned retained jobs. A version identifies the exact reviewed envelope.
export interface OllamaSetupResource {
  readonly resource_id: string; readonly kind: string; readonly state: string; readonly recovery_available: boolean;
  readonly recovery_state?: string; readonly recovery_unavailable_reason?: string;
  readonly cleanup_check_available?: boolean; readonly cleanup_check_state?: string;
  readonly cleanup_check_root_exited?: boolean; readonly cleanup_check_group_empty?: boolean;
}
export interface OllamaSetupJob {
  readonly job_id: string; readonly operation_id: string; readonly operation: LocalModelOperation;
  readonly approved_consent?: { readonly action: string; readonly config_revision: number; readonly endpoint: string; readonly model: string };
  readonly setup_action: string; readonly job_state: string; readonly effect_phase: string; readonly effect_state: string;
  readonly effect_acknowledged: boolean; readonly cleanup_unconfirmed: boolean; readonly blocks_current_action: boolean | null; readonly cancel_requested: boolean;
	readonly persistence_in_flight: boolean;
  readonly created_at: string; readonly updated_at: string; readonly archived: boolean; readonly version: string;
  readonly resources?: readonly OllamaSetupResource[];
}
export interface OllamaSetupJobsPage { readonly jobs: readonly OllamaSetupJob[]; readonly next_cursor?: string; readonly total_exact: boolean; readonly configuration_error?: string; readonly setup_release_pending: boolean }

export interface OnboardingLocalClient {
  readonly readOnboardingLocalModels: (operation_id?: string, model_binding_id?: string) => Promise<LocalModelSnapshot>;
  readonly readOllamaEmbeddingSetup: (operation_id?: string) => Promise<LocalModelSnapshot>;
  readonly startOllamaEmbeddingSetup: (command_id: string, consent: OllamaSetupConsent) => Promise<LocalModelSnapshot>;
  readonly pullOnboardingLocalModel: (input: LocalModelCommand) => Promise<LocalModelSnapshot>;
  readonly cancelOnboardingLocalModel: (operation_id: string, command_id: string, model_binding_id?: string) => Promise<LocalModelSnapshot>;
  readonly cancelOllamaEmbeddingSetup: (operation_id: string, command_id: string) => Promise<LocalModelSnapshot>;
  readonly listOllamaSetupJobs: (cursor?: string) => Promise<OllamaSetupJobsPage>;
  readonly acknowledgeOllamaSetupJob: (job_id: string, expected_version: string) => Promise<OllamaSetupJob>;
  readonly retryOllamaSetupPersistence: (job_id: string, expected_version: string) => Promise<OllamaSetupJob>;
  readonly recoverOllamaSetupProcess: (job_id: string, resource_id: string, expected_version: string, command_id: string) => Promise<OllamaSetupJob>;
  readonly checkOllamaOwnedProcessCleanup: (job_id: string, resource_id: string, expected_version: string) => Promise<OllamaSetupJob>;
}

// Replies are typed by the generated wire layer, not re-validated; the host
// resolves the endpoint and model independently; consent facts only fence the
// previously displayed host observation.
export function onboardingLocalRequests(request: ClientRequest): OnboardingLocalClient {
  const query = async (payload: LocalModelQuery, deadlineMs: number) =>
    (await request('query', OnboardingLocalModelsSchema, { ...payload }, [OnboardingLocalModelsSchema], deadlineMs)) as LocalModelSnapshot;
  const command = async (payload: LocalModelCommand | { readonly action: 'cancel_setup'; readonly operation_id: string; readonly command_id: string }) =>
    (await request('command', OnboardingLocalModelsSchema, { ...payload }, [OnboardingLocalModelsSchema], 15_000)) as LocalModelSnapshot;
  return {
    readOnboardingLocalModels: (operation_id, model_binding_id) =>
      query({ action: 'read', ...(operation_id ? { operation_id } : {}), ...(model_binding_id ? { model_binding_id } : {}) }, 15_000),
    readOllamaEmbeddingSetup: (operation_id) => query({ action: 'read_setup', ...(operation_id ? { operation_id } : {}) }, 30_000),
    startOllamaEmbeddingSetup: (command_id, consent) => command({ action: 'install_and_pull_embedding', command_id, ...consent }),
    pullOnboardingLocalModel: (input) => command({ ...input }),
    cancelOnboardingLocalModel: (operation_id, command_id) => command({ action: 'cancel', operation_id, command_id }),
    cancelOllamaEmbeddingSetup: (operation_id, command_id) => command({ action: 'cancel_setup', operation_id, command_id }),
    listOllamaSetupJobs: async (cursor) => (await request('query', OnboardingLocalModelsSchema,
      { action: 'list_setup_jobs', limit: 50, ...(cursor ? { cursor } : {}) }, [OnboardingLocalModelsSchema], 15_000)) as OllamaSetupJobsPage,
    acknowledgeOllamaSetupJob: async (job_id, expected_version) => (await request('command', OnboardingLocalModelsSchema,
      { action: 'acknowledge_setup_outcome', job_id, expected_version }, [OnboardingLocalModelsSchema], 15_000)) as OllamaSetupJob,
    retryOllamaSetupPersistence: async (job_id, expected_version) => (await request('command', OnboardingLocalModelsSchema,
      { action: 'retry_setup_persistence', job_id, expected_version }, [OnboardingLocalModelsSchema], 15_000)) as OllamaSetupJob,
    recoverOllamaSetupProcess: async (job_id, resource_id, expected_version, command_id) => (await request('command', OnboardingLocalModelsSchema,
      { action: 'recover_setup_process', job_id, resource_id, expected_version, command_id }, [OnboardingLocalModelsSchema], 15_000)) as OllamaSetupJob,
    checkOllamaOwnedProcessCleanup: async (job_id, resource_id, expected_version) => (await request('command', OnboardingLocalModelsSchema,
      { action: 'check_owned_process_cleanup', job_id, resource_id, expected_version }, [OnboardingLocalModelsSchema], 15_000)) as OllamaSetupJob,
  };
}
