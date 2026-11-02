import { OnboardingLocalModelsSchema } from './generated/onboardingLocal.gen';
import type { LocalModelCommand, LocalModelQuery, LocalModelSnapshot } from './generated/onboardingLocal.gen';
import type { ClientRequest } from './clientRequests';

export interface OnboardingLocalClient {
  readonly readOnboardingLocalModels: (operation_id?: string, model_binding_id?: string) => Promise<LocalModelSnapshot>;
  readonly readOllamaEmbeddingSetup: (operation_id?: string) => Promise<LocalModelSnapshot>;
  readonly startOllamaEmbeddingSetup: (command_id: string) => Promise<LocalModelSnapshot>;
  readonly pullOnboardingLocalModel: (input: LocalModelCommand) => Promise<LocalModelSnapshot>;
  readonly cancelOnboardingLocalModel: (operation_id: string, command_id: string, model_binding_id?: string) => Promise<LocalModelSnapshot>;
}

// Replies are typed by the generated wire layer, not re-validated; the host
// resolves the endpoint and the target model, the page never names them.
export function onboardingLocalRequests(request: ClientRequest): OnboardingLocalClient {
  const query = async (payload: LocalModelQuery, deadlineMs: number) =>
    (await request('query', OnboardingLocalModelsSchema, { ...payload }, [OnboardingLocalModelsSchema], deadlineMs)) as LocalModelSnapshot;
  const command = async (payload: LocalModelCommand) =>
    (await request('command', OnboardingLocalModelsSchema, { ...payload }, [OnboardingLocalModelsSchema], 15_000)) as LocalModelSnapshot;
  return {
    readOnboardingLocalModels: (operation_id, model_binding_id) =>
      query({ action: 'read', ...(operation_id ? { operation_id } : {}), ...(model_binding_id ? { model_binding_id } : {}) }, 15_000),
    readOllamaEmbeddingSetup: (operation_id) => query({ action: 'read_setup', ...(operation_id ? { operation_id } : {}) }, 30_000),
    startOllamaEmbeddingSetup: (command_id) => command({ action: 'install_and_pull_embedding', command_id }),
    pullOnboardingLocalModel: (input) => command({ ...input }),
    cancelOnboardingLocalModel: (operation_id, command_id) => command({ action: 'cancel', operation_id, command_id }),
  };
}
