import type { HostClient } from '../../src/bridge/client';
import type { ReviewModel } from '../../src/review/useReview';
import { changesetDiffs, changesetProposal } from './reviewDiffChangeset';

/** Every host-bound action in this fixture says so instead of pretending to reach a host. */
const noHost = () => Promise.reject(new Error('This fixture has no host.'));

/** A review model holding the fixture changeset; it reads nothing and sends nothing. */
export function reviewFixtureModel(log: (action: string) => void = () => {}): ReviewModel {
  const journal = { entries: [], storageError: '', find: () => [], pending: () => undefined,
    submit: (intent: { readonly action: string }) => { log(intent.action); return noHost(); }, retry: noHost, clear: async () => {} };
  return {
    client: { reviewQuery: async (query: { readonly path?: string }) => ({ proposal: changesetProposal, diff: changesetDiffs.get(query.path ?? ''), has_more: false }) } as unknown as HostClient, qualified: true, proposal: changesetProposal, proposals: [changesetProposal], offeredUnlisted: [],
    olderProposalsLoading: false, olderProposalsError: '', retryOlderProposals: () => {}, selected: changesetProposal.proposal_id,
    select: () => {}, selectIn: () => {}, error: '', readError: '', requestedFile: undefined,
    stale: false, loading: false, refresh: () => log('refresh'), actions: [], approving: false, approve: async () => log('approve'), canApprove: true,
    openingEditor: false, openEditor: async (path: string) => log(`open_editor ${path}`), canOpenEditor: true, journal,
  } as unknown as ReviewModel;
}
