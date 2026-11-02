import { OnboardingWorkspaceSchema } from './generated/onboardingWorkspace.gen';
import type { RepositoryRequest, WorkspaceSnapshot } from './generated/onboardingWorkspace.gen';
import type { ClientRequest } from './clientRequests';

export interface OnboardingWorkspaceClient {
  readonly readWorkspace: (id?: string) => Promise<WorkspaceSnapshot>;
  readonly chooseRepository: (id: string) => Promise<WorkspaceSnapshot>;
  readonly cancelRepositoryChoice: (id: string) => Promise<WorkspaceSnapshot>;
}

export function onboardingWorkspaceRequests(request: ClientRequest): OnboardingWorkspaceClient {
  const invoke = async (payload: RepositoryRequest) =>
    (await request(payload.action === 'read' ? 'query' : 'command', OnboardingWorkspaceSchema, { ...payload }, [OnboardingWorkspaceSchema], 15_000)) as WorkspaceSnapshot;
  return {
    readWorkspace: (id) => invoke({ action: 'read', ...(id ? { command_id: id } : {}) }),
    chooseRepository: (id) => invoke({ action: 'choose', command_id: id }),
    cancelRepositoryChoice: (id) => invoke({ action: 'cancel', command_id: id }),
  };
}
