import { ProviderRouteEnrollmentSchema } from './generated/providers.gen';
import type { ConnectionCancelReply, ConnectionCancelRequest, ProviderRouteEnrollment, ProviderRouteEnrollmentReply } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';
import { publishProviderModelInvalidation } from './providerModelInvalidationEvents';

export interface ProviderRouteEnrollmentClient {
  readonly cancelProviderRouteEnrollment: (commandID: string) => Promise<ConnectionCancelReply>;
  readonly enrollProviderRoute: (command: ProviderRouteEnrollment) => Promise<ProviderRouteEnrollmentReply>;
}

// The host validates every enrollment field and the source policy; this client
// sends the command and publishes the model-inventory invalidation it causes.
export function providerRouteEnrollmentRequests(request: ClientRequest): ProviderRouteEnrollmentClient {
  return {
    async cancelProviderRouteEnrollment(commandID) {
      const payload: ConnectionCancelRequest = { action: 'cancel', command_id: commandID };
      return (await request('command', ProviderRouteEnrollmentSchema, { ...payload }, [ProviderRouteEnrollmentSchema])) as ConnectionCancelReply;
    },
    async enrollProviderRoute(command) {
      const reply = (await request('command', ProviderRouteEnrollmentSchema, { ...command }, [ProviderRouteEnrollmentSchema], 0)) as ProviderRouteEnrollmentReply;
      publishProviderModelInvalidation({ cause: 'account_added', accountId: reply.account_id, configurationRevision: reply.resulting_revision });
      return reply;
    },
  };
}
