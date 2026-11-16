import type { ReviewProposal } from '../bridge/generated/review.gen';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

/** A run's review list beyond its first page: rows already seen keep their place, new ones are added once. */
export const mergeById = (base: readonly ReviewProposal[], incoming: readonly ReviewProposal[]): readonly ReviewProposal[] => {
  const seen = new Set(base.map((item) => item.proposal_id));
  const merged = base.slice();
  for (const item of incoming) if (!seen.has(item.proposal_id)) { seen.add(item.proposal_id); merged.push(item); }
  return merged;
};
/** The newer observation of a row replaces the older one in place. */
export const mergeLatestById = (base: readonly ReviewProposal[], incoming: readonly ReviewProposal[]): readonly ReviewProposal[] => {
  const merged = new Map(base.map((item) => [item.proposal_id, item] as const));
  for (const item of incoming) merged.set(item.proposal_id, item);
  return [...merged.values()];
};
export interface OlderPage { readonly view: string; readonly proposals: readonly ReviewProposal[]; readonly loading: boolean; readonly error: string; readonly complete: boolean }
export const blankOlder = (view: string): OlderPage => ({ view, proposals: [], loading: false, error: '', complete: true });
export interface OlderWalk { readonly view: string; readonly cursor: string; readonly retryId: number; active: boolean; outcome: 'active' | 'complete' | 'failed' | 'cancelled' }
export const noteOlderHistory = (runId: string, outcome: string, pages: number, proposals: number, level: 'info' | 'warn' = 'info') =>
  recordDiagnosticMetadata('review.history.older_pages', { run_id: runId, outcome, pages, proposals }, level);
