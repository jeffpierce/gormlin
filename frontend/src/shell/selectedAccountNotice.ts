/**
 * The payer problem with the account the composer will send on, said before
 * the send: the account is disabled, or its sign-in is missing, not a ChatGPT
 * login, shared with another account, or moved to another ChatGPT login. The
 * host's topology words every sentence; this only picks the selected one.
 */
import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';

export function selectedAccountNotice(view: ProviderTopologyPayload | null | undefined, accountID: string | undefined): string | undefined {
  if (!view || !accountID) return undefined;
  const account = view.accounts.find((item) => item.account_id === accountID);
  if (!account) return undefined;
  if (!account.enabled) return `${account.label} is disabled in Admin > Providers. Enable it there, or choose another model.`;
  return view.credentials.find((item) => item.account_id === accountID && item.sign_in_notice)?.sign_in_notice;
}
