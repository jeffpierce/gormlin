import { ProviderAccountSignInSchema, ProviderAccountUpdateSchema } from './generated/providers.gen';
import type {
  ProviderAccountAction, ProviderAccountSignIn, ProviderAccountSignInReply, ProviderAccountUpdate, ProviderAccountUpdateReply,
} from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';
import { publishProviderModelInvalidation } from './providerModelInvalidationEvents';

export interface ProviderAccountClient {
  /** One account Save. `secret` is only sent for replace_key; `model` only for probe. */
  readonly updateProviderAccount: (input: { accountID: string; action: ProviderAccountAction; secret?: string; model?: string }) => Promise<ProviderAccountUpdateReply>;
  /** Opens the vendor's own sign-in for this account where it reads its login. */
  readonly launchProviderAccountSignIn: (accountID: string) => Promise<ProviderAccountSignInReply>;
}

const invalidationCause = (action: ProviderAccountAction) =>
  action === 'remove' ? 'account_removed' as const
    : action === 'enable' ? 'account_enabled' as const
      : action === 'disable' ? 'account_disabled' as const
        : action === 'probe' ? 'compat_dialect_probed' as const : undefined;

// Replies are typed by the generated wire layer, not re-validated. The new key
// travels once in the replace_key command and is never kept or echoed here.
export function providerAccountRequests(request: ClientRequest): ProviderAccountClient {
  return {
    async updateProviderAccount(input) {
      const payload: ProviderAccountUpdate = {
        command_id: crypto.randomUUID(), account_id: input.accountID, action: input.action,
        ...(input.action === 'replace_key' ? { secret: input.secret ?? '' } : {}),
        ...(input.action === 'probe' ? { model: input.model ?? '' } : {}),
      };
      const reply = (await request('command', ProviderAccountUpdateSchema, { ...payload }, [ProviderAccountUpdateSchema], 130_000)) as ProviderAccountUpdateReply;
      const cause = invalidationCause(input.action);
      if (cause) publishProviderModelInvalidation({ cause, accountId: reply.account_id, configurationRevision: reply.resulting_revision });
      return reply;
    },
    async launchProviderAccountSignIn(accountID) {
      const payload: ProviderAccountSignIn = { command_id: crypto.randomUUID(), account_id: accountID };
      return (await request('command', ProviderAccountSignInSchema, { ...payload }, [ProviderAccountSignInSchema], 35_000)) as ProviderAccountSignInReply;
    },
  };
}
