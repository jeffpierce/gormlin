import { OnboardingAPIKeySchema } from './generated/providers.gen';
import type { APIKeyConnectCommand, APIKeyConnectReply, ConnectionCancelReply, ConnectionCancelRequest } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface OnboardingAPIKeyClient {
  readonly cancelOnboardingAPIKey: (commandID: string) => Promise<ConnectionCancelReply>;
  readonly connectOnboardingAPIKey: (input: APIKeyConnectCommand) => Promise<APIKeyConnectReply>;
}

// The host validates the whole connect command (identities, provider set, the
// compat block, the secret bounds); this client only sends it. The secret is
// sent once and never kept.
export function onboardingAPIKeyRequests(request: ClientRequest): OnboardingAPIKeyClient {
  return {
    async cancelOnboardingAPIKey(commandID) {
      const payload: ConnectionCancelRequest = { action: 'cancel', command_id: commandID };
      return (await request('command', OnboardingAPIKeySchema, { ...payload }, [OnboardingAPIKeySchema])) as ConnectionCancelReply;
    },
    async connectOnboardingAPIKey(input) {
      return (await request('command', OnboardingAPIKeySchema, { ...input }, [OnboardingAPIKeySchema], 0)) as APIKeyConnectReply;
    },
  };
}
