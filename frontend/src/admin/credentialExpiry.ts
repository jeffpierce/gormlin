import type { ProviderTopologyCredential } from '../bridge/generated/providers.gen';
import { adminTime } from './adminTime';

/**
 * What the Credentials row says about expiry, from what the host observed.
 * Keys never expire; a sign-in file reports its access token's expiry (the
 * refresh token's expiry is not recorded by either sign-in file, so it is
 * said to be unrecorded rather than guessed).
 */
export function credentialExpiryText(credential: ProviderTopologyCredential, now: number = Date.now()): string | undefined {
  if (credential.source_class === 'environment' || credential.source_class === 'pasted_key') return 'Does not expire';
  if (credential.source_class === 'local_endpoint') return 'Does not expire (no credential)';
  if (credential.source_class !== 'sign_in_file') return undefined;
  if (credential.expiry_cause) return `Expiry unreadable: ${credential.expiry_cause}`;
  if (!credential.access_expires_at) return undefined;
  const at = Date.parse(credential.access_expires_at);
  if (Number.isNaN(at)) return `Expiry unreadable: host sent ${credential.access_expires_at}`;
  const when = adminTime(credential.access_expires_at);
  return at <= now
    ? `Access token expired ${when}; it is renewed from the refresh token on next use (refresh-token expiry is not recorded)`
    : `Access token expires ${when} (refresh-token expiry is not recorded)`;
}
