import { CodexInstallSchema } from './generated/providers.gen';
import type { CodexInstallObservation, CodexInstallRequest, CodexInstallState } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface CodexInstallClient {
  readCodexInstall(): Promise<CodexInstallObservation>;
  installCodex(): Promise<CodexInstallObservation>;
  cancelCodexInstall(commandID: string): Promise<CodexInstallObservation>;
}

export const codexInstallActive = (state: CodexInstallState): boolean => ['starting', 'running', 'cancelling'].includes(state);

export function codexInstallRequests(request: ClientRequest): CodexInstallClient {
  const send = async (kind: 'query' | 'command', payload: CodexInstallRequest) =>
    (await request(kind, CodexInstallSchema, { ...payload }, [CodexInstallSchema], 30_000)) as CodexInstallObservation;
  return {
    readCodexInstall: () => send('query', { action: 'read' }),
    installCodex: () => send('command', { action: 'install' }),
    cancelCodexInstall: (command_id) => send('command', { action: 'cancel', command_id }),
  };
}
