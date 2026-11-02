export type ProviderModelInvalidationCause = 'account_removed' | 'account_added' | 'account_enabled' | 'account_disabled' | 'compat_dialect_probed';

export interface ProviderModelInvalidation {
  readonly cause: ProviderModelInvalidationCause;
  readonly accountId: string;
  readonly configurationRevision: number;
}

const listeners = new Set<(event: ProviderModelInvalidation) => void>();

export function publishProviderModelInvalidation(event: ProviderModelInvalidation): void {
  if (!event.accountId || !Number.isSafeInteger(event.configurationRevision) || event.configurationRevision < 1) return;
  for (const listener of listeners) listener(event);
}

export function subscribeProviderModelInvalidation(listener: (event: ProviderModelInvalidation) => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
